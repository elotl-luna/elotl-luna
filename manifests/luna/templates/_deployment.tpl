{{- /*
Copyright The Luna Authors
SPDX-License-Identifier: Apache-2.0
*/ -}}
{{- define "luna.resources.sub" -}}
{{- if .cpu }}
cpu: {{ .cpu }}
{{- end }}
{{- if .memory }}
memory: {{ .memory }}
{{- end }}
{{- if index . "ephemeral-storage" }}
ephemeral-storage: {{ index . "ephemeral-storage" }}
{{- end }}
{{- end }}

{{- define "luna.resources" -}}
{{- if .resources }}
resources:
  {{- with .resources.requests }}
  {{- if or .cpu .memory (index . "ephemeral-storage") }}
  requests:
    {{- include "luna.resources.sub" . | nindent 4 }}
  {{- end }}
  {{- end }}
  {{- with .resources.limits }}
  {{- if or .cpu .memory (index . "ephemeral-storage") }}
  limits:
    {{- include "luna.resources.sub" . | nindent 4 }}
  {{- end }}
  {{- end }}
{{- end }}
{{- end }}
