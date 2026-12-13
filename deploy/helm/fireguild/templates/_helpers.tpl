{{- define "fireguild.name" -}}
{{- .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "fireguild.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "fireguild.selector" -}}
app.kubernetes.io/name: {{ include "fireguild.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "fireguild.labels" -}}
{{ include "fireguild.selector" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end -}}

{{- define "fireguild.config" -}}
{{- $base := dict
  "listen" ":8080"
  "data_dir" "/srv/data"
  "public_url" (required "set publicURL, for example https://guild.example.com" .Values.publicURL)
  "trust_proxy" .Values.trustProxy
  "code_mode" (dict "enabled" .Values.codeMode.enabled)
  "metrics" (dict "enabled" .Values.metrics.enabled)
  "egress" (dict "allow" .Values.egress.allow)
-}}
{{- toYaml (mergeOverwrite $base (deepCopy .Values.config)) -}}
{{- end -}}
