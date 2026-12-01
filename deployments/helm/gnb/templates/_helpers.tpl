{{/* Copyright (c) 2026 MakeMyTechnology. All rights reserved. */}}

{{/* Fully-qualified release-scoped name for an NF, e.g. "rel-gnb-odu". */}}
{{- define "gnb.fullname" -}}
{{- printf "%s-%s" .Release.Name .Component | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* Common labels. */}}
{{- define "gnb.labels" -}}
app.kubernetes.io/name: gnb
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: {{ .Component }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}

{{/* Selector labels (stable subset). */}}
{{- define "gnb.selectorLabels" -}}
app.kubernetes.io/name: gnb
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: {{ .Component }}
{{- end -}}

{{/* Image ref for an NF: <registry>gnb-<bin>:<tag>. */}}
{{- define "gnb.image" -}}
{{- printf "%sgnb-%s:%s" .Values.image.registry .Bin .Values.image.tag -}}
{{- end -}}

{{/* Service DNS name for a peer NF, release-scoped. Used by configs
     so endpoints track the deployment instead of being hard-coded. */}}
{{- define "gnb.peer" -}}
{{- printf "%s-%s" .Release.Name . -}}
{{- end -}}

{{/* Durable single-writer state claim for the SMO topology and related state. */}}
{{- define "gnb.smoStateClaim" -}}
{{- if .Values.smo.state.existingClaim -}}
{{- .Values.smo.state.existingClaim -}}
{{- else -}}
{{- printf "%s-smo-state" .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{/* Reject stale topology seed shapes before an invalid document reaches SMO. */}}
{{- define "gnb.validateTopologySeed" -}}
{{- $seed := .Values.smo.topologySeed -}}
{{- if ne (toString $seed.schema_version) "mmt.smo.topology/v1" -}}
{{- fail "smo.topologySeed.schema_version must be mmt.smo.topology/v1" -}}
{{- end -}}
{{- if ne (toString $seed.revision) "0" -}}
{{- fail "smo.topologySeed.revision must be 0 for initialize-only state" -}}
{{- end -}}
{{- if not (kindIs "slice" $seed.components) -}}
{{- fail "smo.topologySeed.components must be an array" -}}
{{- end -}}
{{- if not (kindIs "slice" $seed.gnbs) -}}
{{- fail "smo.topologySeed.gnbs must be an array" -}}
{{- end -}}
{{- range $index, $component := $seed.components -}}
{{- if not (hasKey $component "observability") -}}
{{- fail (printf "smo.topologySeed.components[%d].observability is required" $index) -}}
{{- end -}}
{{- $observability := get $component "observability" -}}
{{- if not (kindIs "map" $observability) -}}
{{- fail (printf "smo.topologySeed.components[%d].observability must be an object" $index) -}}
{{- end -}}
{{- if not (hasKey $observability "effective_config_instance") -}}
{{- fail (printf "smo.topologySeed.components[%d].observability.effective_config_instance is required" $index) -}}
{{- end -}}
{{- if not (hasKey $observability "auth_mode") -}}
{{- fail (printf "smo.topologySeed.components[%d].observability.auth_mode is required" $index) -}}
{{- end -}}
{{- if not (hasKey $observability "bearer_token_file") -}}
{{- fail (printf "smo.topologySeed.components[%d].observability.bearer_token_file is required" $index) -}}
{{- end -}}
{{- $effectiveURL := toString (get $observability "effective_config_url") -}}
{{- $effectiveInstance := toString (get $observability "effective_config_instance") -}}
{{- if and (eq $effectiveURL "") (ne $effectiveInstance "") -}}
{{- fail (printf "smo.topologySeed.components[%d] effective_config_instance must be empty without effective_config_url" $index) -}}
{{- end -}}
{{- if and (ne $effectiveURL "") (eq $effectiveInstance "") -}}
{{- fail (printf "smo.topologySeed.components[%d] effective_config_instance is required with effective_config_url" $index) -}}
{{- end -}}
{{- $authMode := toString (get $observability "auth_mode") -}}
{{- $bearerFile := toString (get $observability "bearer_token_file") -}}
{{- if eq $authMode "none" -}}
{{- if ne $bearerFile "" -}}
{{- fail (printf "smo.topologySeed.components[%d] bearer_token_file must be empty for auth_mode none" $index) -}}
{{- end -}}
{{- else if eq $authMode "bearer-file" -}}
{{- if or (eq $bearerFile "") (not (hasPrefix "/" $bearerFile)) -}}
{{- fail (printf "smo.topologySeed.components[%d] bearer_token_file must be an absolute path for auth_mode bearer-file" $index) -}}
{{- end -}}
{{- else -}}
{{- fail (printf "smo.topologySeed.components[%d].observability.auth_mode must be none or bearer-file" $index) -}}
{{- end -}}
{{- end -}}
{{- end -}}
