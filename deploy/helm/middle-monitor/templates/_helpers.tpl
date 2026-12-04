{{- define "mm.fullname" -}}
{{- if contains .Chart.Name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name .Chart.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "mm.labels" -}}
app.kubernetes.io/name: {{ .Chart.Name }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end -}}

{{/* Selector labels for one component: (dict "ctx" . "component" "api") */}}
{{- define "mm.selector" -}}
app.kubernetes.io/name: {{ .ctx.Chart.Name }}
app.kubernetes.io/instance: {{ .ctx.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{- define "mm.image" -}}
{{- printf "%s/middle-monitor-%s:%s" .ctx.Values.image.registry .name (.ctx.Values.image.tag | default .ctx.Chart.AppVersion) -}}
{{- end -}}

{{- define "mm.secretName" -}}
{{- .Values.secrets.existingSecret | default (include "mm.fullname" .) -}}
{{- end -}}

{{/* A value kept across upgrades: the one given, else the one already stored, else a new one. */}}
{{- define "mm.persisted" -}}
{{- $stored := lookup "v1" "Secret" .ctx.Release.Namespace (include "mm.fullname" .ctx) -}}
{{- if .value -}}
{{- .value -}}
{{- else if and $stored $stored.data (hasKey $stored.data .key) -}}
{{- index $stored.data .key | b64dec -}}
{{- else -}}
{{- .generate -}}
{{- end -}}
{{- end -}}

{{- define "mm.dbHost" -}}
{{- if .Values.postgresql.enabled -}}{{ include "mm.fullname" . }}-postgresql{{- else -}}{{ required "postgresql.external.host is required when postgresql.enabled is false" .Values.postgresql.external.host }}{{- end -}}
{{- end -}}

{{- define "mm.opensearchUrl" -}}
{{- if .Values.opensearch.enabled -}}http://{{ include "mm.fullname" . }}-opensearch:9200{{- else -}}{{ required "opensearch.externalUrl is required when opensearch.enabled is false" .Values.opensearch.externalUrl }}{{- end -}}
{{- end -}}

{{- define "mm.kafkaBrokers" -}}
{{- if .Values.kafka.enabled -}}{{ include "mm.fullname" . }}-kafka:9092{{- else -}}{{ required "kafka.externalBrokers is required when kafka.enabled is false" .Values.kafka.externalBrokers }}{{- end -}}
{{- end -}}

{{/* Environment shared by the api, receiver and worker. */}}
{{- define "mm.appEnv" -}}
{{- $pg := .Values.postgresql -}}
- name: DB_HOST
  value: {{ include "mm.dbHost" . | quote }}
- name: DB_PORT
  value: {{ ternary "5432" ($pg.external.port | toString) $pg.enabled | quote }}
- name: DB_NAME
  value: {{ ternary $pg.database $pg.external.database $pg.enabled | quote }}
- name: DB_USER
  value: {{ ternary $pg.user $pg.external.user $pg.enabled | quote }}
- name: DB_SSLMODE
  value: {{ ternary "disable" $pg.external.sslmode $pg.enabled | quote }}
- name: DB_PASSWORD
  valueFrom:
    secretKeyRef:
      {{- if or $pg.enabled (not $pg.external.existingSecret) }}
      name: {{ include "mm.secretName" . }}
      key: DB_PASSWORD
      {{- else }}
      name: {{ $pg.external.existingSecret }}
      key: {{ $pg.external.passwordKey }}
      {{- end }}
- name: JWT_SECRET
  valueFrom:
    secretKeyRef:
      name: {{ include "mm.secretName" . }}
      key: JWT_SECRET
- name: CREDENTIALS_ENCRYPTION_KEY
  valueFrom:
    secretKeyRef:
      name: {{ include "mm.secretName" . }}
      key: CREDENTIALS_ENCRYPTION_KEY
- name: OPENSEARCH_URL
  value: {{ include "mm.opensearchUrl" . | quote }}
- name: KAFKA_BROKERS
  value: {{ include "mm.kafkaBrokers" . | quote }}
- name: FRONTEND_URL
  value: {{ required "publicUrl is required" .Values.publicUrl | trimSuffix "/" | quote }}
- name: PUBLIC_API_URL
  value: {{ .Values.publicUrl | trimSuffix "/" | quote }}
- name: LOG_LEVEL
  value: {{ .Values.logLevel | quote }}
- name: BLOCK_PRIVATE_TARGETS
  value: {{ .Values.blockPrivateTargets | toString | quote }}
{{- with .Values.extraEnv }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{- define "mm.smtpEnv" -}}
- name: SMTP_HOST
  value: {{ .Values.smtp.host | quote }}
- name: SMTP_PORT
  value: {{ .Values.smtp.port | toString | quote }}
- name: SMTP_USER
  value: {{ .Values.smtp.user | quote }}
- name: SMTP_FROM
  value: {{ .Values.smtp.from | quote }}
- name: SMTP_PASS
  valueFrom:
    secretKeyRef:
      name: {{ include "mm.secretName" . }}
      key: SMTP_PASS
      optional: true
{{- end -}}

{{/* Holds a pod until the api answers: it runs the migrations before listening. */}}
{{- define "mm.waitForApi" -}}
- name: wait-for-api
  image: {{ include "mm.image" (dict "ctx" . "name" "api") }}
  imagePullPolicy: {{ .Values.image.pullPolicy }}
  command: ["sh", "-c", "until wget -qO- http://{{ include "mm.fullname" . }}-api:8080/healthz >/dev/null 2>&1; do sleep 2; done"]
{{- end -}}

{{- define "mm.scheduling" -}}
{{- with .Values.imagePullSecrets }}
imagePullSecrets:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.nodeSelector }}
nodeSelector:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.tolerations }}
tolerations:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.affinity }}
affinity:
  {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}
