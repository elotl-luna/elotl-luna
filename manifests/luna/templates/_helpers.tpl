{{- /*
Copyright The Luna Authors
SPDX-License-Identifier: Apache-2.0
*/ -}}
{{/*
Domain of Luna's label, annotation and webhook names. Must match
labelkeys.Domain in pkg/labelkeys; it is compiled into the binaries, so it is
deliberately not a chart value.
*/}}
{{- define "luna.labelDomain" -}}
elotl.co
{{- end }}

{{/*
Expand the name of the chart.
*/}}
{{- define "luna.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "luna.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*

*/}}
{{- define "luna.managerFullname" -}}
{{ include "luna.fullname" . }}-manager
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "luna.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "luna.labels" -}}
helm.sh/chart: {{ include "luna.chart" . }}
{{ include "luna.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "luna.selectorLabels" -}}
app.kubernetes.io/name: {{ include "luna.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Webhook fullname
*/}}
{{- define "luna.webhookFullname" -}}
{{ include "luna.fullname" . }}-webhook
{{- end }}


{{/*
Webhook common labels
*/}}
{{- define "luna.webhookLabels" -}}
helm.sh/chart: {{ include "luna.chart" . }}
{{ include "luna.webhookSelectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Webhook selector labels
*/}}
{{- define "luna.webhookSelectorLabels" -}}
app.kubernetes.io/name: {{ include "luna.name" . }}-webhook
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
binSelectInstanceFamilyExclusions was renamed to binSelectNodeTypeFamilyExclusions.
*/}}
{{- define "luna.configMap.binSelectNodeTypeFamilyExclusions" -}}
{{- if .Values.binSelectNodeTypeFamilyExclusions -}}
{{- .Values.binSelectNodeTypeFamilyExclusions | toYaml | nindent 10 -}}
{{- else -}}
{{- .Values.binSelectInstanceFamilyExclusions | toYaml | nindent 10 -}}
{{- end -}}
{{- end -}}
