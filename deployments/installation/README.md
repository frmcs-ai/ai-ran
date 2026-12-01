# Runtime installation inputs

Read [host installation](../../docs/host-installation.md) before using these files.

- `ubuntu-24.04-amd64.seed.example.json`: builder input. Complete target-specific
  policies, credentials, payloads and package roots first; `gnb-host-lock` then
  resolves versions/archive hashes and file hashes. The target installer rejects
  this unlocked seed. Paths, account IDs and limits are example deployment values.
- `aws-host.example.json`: fresh-AMI provisioning input; replace all placeholders
  with reviewed AWS resource IDs. The script does not search for a newest image
  or open security-group rules.
- `provision-aws-host.sh CONFIG plan|apply`: workstation-side EC2 provisioning,
  separate from host preparation and signed NF activation.

No tests, builds or AWS runs were performed for this implementation. Do not
treat the example dependency roots as a qualified bill of materials for every
OAI/DPDK/RF variant. Retain and review generated lock files with release evidence.
