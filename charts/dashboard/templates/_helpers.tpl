{{- define "dashboard.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "dashboard.selectorLabels" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "dashboard.labels" -}}
{{ include "dashboard.selectorLabels" . }}
app.kubernetes.io/part-of: kybernate
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end -}}

{{- define "dashboard.image" -}}
{{- printf "%s:%s" .Values.image.repository (.Values.image.tag | default .Chart.AppVersion) -}}
{{- end -}}

{{/* The sign-in methods for --auth. */}}
{{- define "dashboard.authMethods" -}}
{{- $m := list -}}
{{- if .Values.auth.token -}}{{- $m = append $m "token" -}}{{- end -}}
{{- if .Values.auth.oidc.enabled -}}{{- $m = append $m "oidc" -}}{{- end -}}
{{- if .Values.auth.proxy.enabled -}}{{- $m = append $m "proxy" -}}{{- end -}}
{{- if not $m -}}{{- fail "turn on at least one of auth.token, auth.oidc.enabled and auth.proxy.enabled" -}}{{- end -}}
{{- join "," $m -}}
{{- end -}}

{{- define "dashboard.sessionSecret" -}}
{{- default (printf "%s-session" (include "dashboard.fullname" .)) .Values.auth.sessionSecretName -}}
{{- end -}}
