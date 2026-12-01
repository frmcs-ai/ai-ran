#!/usr/bin/env bash
# Fresh runtime host only: no restore snapshot, source checkout, user-data
# installer, package build, generated credentials or network-rule fallback.
set -euo pipefail
die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
[ "$#" -eq 2 ] || die "usage: $0 REVIEWED_AWS_HOST_JSON plan|apply"
CONFIG=$1
OPERATION=$2
[ "$OPERATION" = plan ] || [ "$OPERATION" = apply ] || die "operation must be plan or apply"
[ -f "$CONFIG" ] && [ ! -L "$CONFIG" ] || die "configuration must be a regular file"
for executable in aws jq sha256sum; do command -v "$executable" >/dev/null || die "workstation needs $executable"; done
case "$(uname -s)" in MINGW*|MSYS*) export MSYS_NO_PATHCONV=1 ;; esac
jq -e '
  .schemaVersion == "mmt.gnb.aws-install-host/v1" and
  ((keys | sort) == (["schemaVersion","profile","region","availabilityZone","instanceName","projectTag","instanceType","baseAMI","imageOwner","architecture","rootDeviceName","rootVolumeGB","rootVolumeType","deleteOnTermination","encrypted","subnetId","securityGroupId","keyName","instanceProfileName"] | sort)) and
  ([.profile,.region,.availabilityZone,.instanceName,.projectTag,.instanceType,.keyName,.instanceProfileName] | all(type == "string" and test("^[A-Za-z0-9][A-Za-z0-9_.-]+$"))) and
  (.baseAMI | test("^ami-[a-f0-9]+$")) and (.imageOwner | test("^[0-9]{12}$")) and
  (.subnetId | test("^subnet-[a-f0-9]+$")) and (.securityGroupId | test("^sg-[a-f0-9]+$")) and
  (.architecture == "x86_64" or .architecture == "arm64") and
  (.rootDeviceName | test("^/dev/[a-z0-9]+$")) and
  (.rootVolumeGB | type == "number" and . > 0 and floor == .) and
  .rootVolumeType == "gp3" and .deleteOnTermination == false and .encrypted == true
' "$CONFIG" >/dev/null || die "invalid/placeholder/unknown host configuration; retention and encryption are mandatory"
get() { jq -er --arg key "$1" '.[$key]' "$CONFIG"; }
PROFILE=$(get profile)
REGION=$(get region)
NAME=$(get instanceName)
PROJECT=$(get projectTag)
AMI=$(get baseAMI)
OWNER=$(get imageOwner)
SUBNET=$(get subnetId)
SG=$(get securityGroupId)
INSTANCE_TYPE=$(get instanceType)
KEY=$(get keyName)
INSTANCE_PROFILE=$(get instanceProfileName)
aws_cli=(aws --profile "$PROFILE" --region "$REGION" --no-cli-pager)

# All checks up to the explicit apply branch are read-only.
IMAGE=$("${aws_cli[@]}" ec2 describe-images --image-ids "$AMI" --owners "$OWNER" --output json)
jq -e --slurpfile c "$CONFIG" '
  (.Images | length) == 1 and .Images[0].State == "available" and
  .Images[0].Architecture == $c[0].architecture and
  .Images[0].RootDeviceType == "ebs" and .Images[0].RootDeviceName == $c[0].rootDeviceName and
  (.Images[0].BlockDeviceMappings | length) == 1 and
  .Images[0].BlockDeviceMappings[0].Ebs.VolumeSize <= $c[0].rootVolumeGB
' <<<"$IMAGE" >/dev/null || die "AMI owner/state/architecture/root layout/size differs; one EBS root required"
NETWORK=$("${aws_cli[@]}" ec2 describe-subnets --subnet-ids "$SUBNET" --output json)
jq -e --slurpfile c "$CONFIG" '.Subnets | length == 1 and .[0].AvailabilityZone == $c[0].availabilityZone and .[0].State == "available"' <<<"$NETWORK" >/dev/null || die "subnet/AZ mismatch"
VPC=$(jq -er '.Subnets[0].VpcId' <<<"$NETWORK")
GROUP=$("${aws_cli[@]}" ec2 describe-security-groups --group-ids "$SG" --output json)
jq -e --arg vpc "$VPC" '.SecurityGroups | length == 1 and .[0].VpcId == $vpc' <<<"$GROUP" >/dev/null || die "security group and subnet VPC differ"
"${aws_cli[@]}" ec2 describe-key-pairs --key-names "$KEY" >/dev/null
"${aws_cli[@]}" iam get-instance-profile --instance-profile-name "$INSTANCE_PROFILE" >/dev/null
SHAPE=$("${aws_cli[@]}" ec2 describe-instance-types --instance-types "$INSTANCE_TYPE" --output json)
jq -e --slurpfile c "$CONFIG" '.InstanceTypes[0].ProcessorInfo.SupportedArchitectures | index($c[0].architecture) != null' <<<"$SHAPE" >/dev/null || die "instance type does not support selected architecture"
EXISTING=$("${aws_cli[@]}" ec2 describe-instances --filters "Name=tag:Name,Values=$NAME" "Name=instance-state-name,Values=pending,running,stopping,stopped" --output json)
COUNT=$(jq '[.Reservations[].Instances[]] | length' <<<"$EXISTING")
# Deliberately do not adopt, restart or modify an existing machine by name.
# Retained hosts use the established explicit start workflow, not fresh install.
[ "$COUNT" -eq 0 ] || die "an instance named $NAME already exists; inspect it and use its explicit start workflow"
REQUEST=$(jq '{
  ImageId:.baseAMI,InstanceType:.instanceType,MinCount:1,MaxCount:1,
  KeyName:.keyName,SubnetId:.subnetId,SecurityGroupIds:[.securityGroupId],
  IamInstanceProfile:{Name:.instanceProfileName},
  MetadataOptions:{HttpTokens:"required",HttpEndpoint:"enabled"},
  BlockDeviceMappings:[{DeviceName:.rootDeviceName,Ebs:{VolumeSize:.rootVolumeGB,VolumeType:.rootVolumeType,DeleteOnTermination:.deleteOnTermination,Encrypted:.encrypted}}],
  TagSpecifications:[{ResourceType:"instance",Tags:[{Key:"Name",Value:.instanceName},{Key:"project",Value:.projectTag}]},{ResourceType:"volume",Tags:[{Key:"Name",Value:(.instanceName+"-root")},{Key:"project",Value:.projectTag}]}]
}' "$CONFIG")
if [ "$OPERATION" = plan ]; then printf '%s\n' "$REQUEST"; exit 0; fi
# Stable idempotency token prevents duplicate launches if the caller loses the
# first response. Altered launch inputs with the same name fail at AWS.
TOKEN=$(printf '%s' "$REGION/$PROJECT/$NAME" | sha256sum)
TOKEN=${TOKEN%% *}
CREATED=$("${aws_cli[@]}" ec2 run-instances --client-token "$TOKEN" --cli-input-json "$REQUEST" --output json)
ID=$(jq -er '.Instances[0].InstanceId' <<<"$CREATED")
printf 'Created %s. Root EBS retention enabled; no software installed or NF started.\n' "$ID" >&2
# No waiter: the returned machine may still be pending. Read its status before
# making the separate pinned host-install request through authenticated SSH/SSM.
printf '%s\n' "$CREATED" | jq '{instances:[.Instances[] | {instanceId:.InstanceId,state:.State.Name,privateIp:.PrivateIpAddress,publicIp:.PublicIpAddress}]}'
