{{/* Names, labels and the shared environment of the app's pods. */}}

{{- define "argus.name" -}}{{ .Release.Name }}{{- end -}}

{{- define "argus.labels" -}}
app.kubernetes.io/part-of: argus
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
{{- end -}}

{{/* selector labels: (dict "ctx" . "component" "app") */}}
{{- define "argus.selector" -}}
app.kubernetes.io/name: argus
app.kubernetes.io/instance: {{ .ctx.Release.Name }}
app.kubernetes.io/component: {{ .component }}
{{- end -}}

{{/* Datadog unified service tags on pod labels: (dict "ctx" . "service" "argus-api") */}}
{{- define "argus.ddLabels" -}}
{{- if .ctx.Values.datadog.enabled }}
tags.datadoghq.com/env: {{ .ctx.Values.env | quote }}
tags.datadoghq.com/service: {{ .service | quote }}
tags.datadoghq.com/version: {{ .ctx.Chart.AppVersion | quote }}
{{- end }}
{{- end -}}

{{- define "argus.appImage" -}}
{{- $i := .Values.images.app -}}
{{- required "images.app.repository is required" $i.repository }}:{{ required "images.app.tag is required" $i.tag }}
{{- end -}}

{{- define "argus.edgeImage" -}}
{{- $i := .Values.images.edge -}}
{{ $i.repository }}:{{ $i.tag }}
{{- end -}}

{{- define "argus.uploadsBucket" -}}
{{- if .Values.uploadsBucket -}}{{ .Values.uploadsBucket }}
{{- else if .Values.local.enabled -}}argus-uploads-local
{{- else -}}{{ fail "uploadsBucket is required when local.enabled is false" }}
{{- end -}}
{{- end -}}

{{/* One optional key of the Secret as an env var of the same name: (dict "ctx" . "key" "ARGUS_API_TOKEN") */}}
{{- define "argus.secretEnv" -}}
- name: {{ .name | default .key }}
  valueFrom:
    secretKeyRef:
      name: {{ .secret | default .ctx.Values.secrets.name }}
      key: {{ .key }}
      optional: {{ .optional | default false }}
{{- end -}}

{{/* argus.yaml, the settings of every pod of the app image: .Values.config over what the chart knows itself. */}}
{{- define "argus.config" -}}
{{- $own := dict "env" .Values.env "uploads_bucket" (include "argus.uploadsBucket" .)
      "edge_secret_file" "/run/secrets/argus/ARGUS_ORIGIN_SHARED_SECRET" "secrets_key_file" "/run/secrets/argus/ARGUS_SECRETS_KEY" -}}
{{- if .Values.local.enabled -}}
{{- $_ := set $own "api_token_file" "/run/secrets/argus/ARGUS_API_TOKEN" -}}
{{- /* Without an Agent in the cluster (up.sh installs one when DD_API_KEY is set) nothing would take the telemetry. */}}
{{- if not .Values.datadog.enabled }}{{ $_ := set $own "telemetry" "none" }}{{ end -}}
{{- end -}}
{{- toYaml (mergeOverwrite $own (deepCopy .Values.config)) -}}
{{- end -}}

{{/* On the pods, so that they start again when the settings change. */}}
{{- define "argus.configSum" -}}
checksum/config: {{ include "argus.config" . | sha256sum }}
{{- end -}}

{{/* The environment of every pod of the app image (app, relay, worker, migrate), which is the database and the
     standard variables of Datadog and the AWS SDK: (dict "ctx" . "service" "argus-api") */}}
{{- define "argus.appEnv" -}}
{{- $ctx := .ctx -}}
- name: DD_ENV
  value: {{ $ctx.Values.env | quote }}
- name: DD_SERVICE
  value: {{ .service | quote }}
- name: DD_VERSION
  value: {{ $ctx.Chart.AppVersion | quote }}
{{- if $ctx.Values.local.enabled }}
{{- /* The app's own role (local.postgres.appUser): no SUPERUSER, no BYPASSRLS, so row-level security applies.
     The admin role (local.postgres.user) reaches only the migrate Job's db-roles init container. */}}
{{ include "argus.secretEnv" (dict "ctx" $ctx "key" "POSTGRES_APP_PASSWORD") }}
- name: ARGUS_DATABASE_URL
  value: "postgresql://{{ $ctx.Values.local.postgres.appUser }}:$(POSTGRES_APP_PASSWORD)@{{ $ctx.Release.Name }}-postgres:5432/{{ $ctx.Values.local.postgres.database }}"
# SeaweedFS stands in for R2/S3: the standard AWS SDK variables, so the SDK needs no Argus-specific setting.
- name: AWS_ENDPOINT_URL_S3
  value: "http://{{ $ctx.Release.Name }}-seaweedfs:8333"
- name: AWS_REGION
  value: us-east-1
{{ include "argus.secretEnv" (dict "ctx" $ctx "key" "S3_ACCESS_KEY_ID" "name" "AWS_ACCESS_KEY_ID") }}
{{ include "argus.secretEnv" (dict "ctx" $ctx "key" "S3_SECRET_ACCESS_KEY" "name" "AWS_SECRET_ACCESS_KEY") }}
{{- else }}
{{ include "argus.secretEnv" (dict "ctx" $ctx "key" "ARGUS_DATABASE_URL") }}
{{- with $ctx.Values.awsRegion }}
# The AWS SDK (uploads, models, permissions) takes its credentials from the node's role and its region from here.
- name: AWS_REGION
  value: {{ . | quote }}
{{- end }}
{{- end }}
{{- include "argus.telemetryEnv" $ctx }}
{{- with $ctx.Values.extraEnv }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{/* Volumes for the pods of the app image: a writable /tmp on a read-only root filesystem, the folder with argus.yaml,
     and the files with the credentials that it names.
     The containers work in the folder with argus.yaml, which is where the program looks for the file. */}}
{{- define "argus.appVolumeMounts" -}}
- name: tmp
  mountPath: /tmp
- name: config
  mountPath: /etc/argus
  readOnly: true
- name: secrets
  mountPath: /run/secrets/argus
  readOnly: true
{{- end -}}
{{- define "argus.appVolumes" -}}
- name: tmp
  emptyDir: {}
- name: config
  configMap:
    name: {{ .Release.Name }}-config
# Only what the program reads itself, so the passwords of the other containers stay out.
- name: secrets
  secret:
    secretName: {{ .Values.secrets.name }}
    optional: true
    items:
      {{- range concat (list "ARGUS_ORIGIN_SHARED_SECRET" "ARGUS_API_TOKEN" "ARGUS_SECRETS_KEY") .Values.secrets.files }}
      - { key: {{ . }}, path: {{ . }} }
      {{- end }}
{{- end -}}

{{/* Wait until Postgres answers and, with migrated, until the migrate Job has made the tables:
     (dict "ctx" . "service" "argus-api" "migrated" true) */}}
{{- define "argus.waitForDeps" -}}
{{- $ctx := .ctx -}}
{{- if or $ctx.Values.local.enabled .migrated }}
- name: wait-for-deps
  image: {{ include "argus.appImage" $ctx }}
  imagePullPolicy: {{ $ctx.Values.images.app.pullPolicy }}
  securityContext: {{- toYaml $ctx.Values.containerSecurityContext | nindent 4 }}
    readOnlyRootFilesystem: true
  workingDir: /etc/argus
  args: ["wait"{{ if .migrated }}, "--migrated"{{ end }}]
  env: {{- include "argus.appEnv" (dict "ctx" $ctx "service" .service) | nindent 4 }}
  resources:
    requests: { cpu: 10m, memory: 32Mi }
    limits: { memory: 128Mi }
  volumeMounts: {{- include "argus.appVolumeMounts" $ctx | nindent 4 }}
{{- end }}
{{- end -}}

{{- define "argus.scheduling" -}}
{{- with .Values.nodeSelector }}
nodeSelector: {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.tolerations }}
tolerations: {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.affinity }}
affinity: {{- toYaml . | nindent 2 }}
{{- end }}
{{- with .Values.imagePullSecrets }}
imagePullSecrets: {{- toYaml . | nindent 2 }}
{{- end }}
{{- end -}}


{{/* Create or update the app's Postgres role as the admin role, before migrate runs as the app (templates/db-roles.yaml).
     Locally against the chart's own Postgres, on AWS against RDS (database.roles). */}}
{{- define "argus.dbRoles" -}}
{{- $l := .Values.local.postgres }}
{{- $r := .Values.database.roles }}
{{- if or .Values.local.enabled $r.enabled }}
{{- $local := .Values.local.enabled }}
{{- $host := ternary (printf "%s-postgres" .Release.Name) $r.host $local }}
{{- $secret := ternary .Values.secrets.name $r.secretName $local }}
{{- $dd := and (not $local) $r.datadogUser }}
- name: db-roles
  image: {{ ternary $l.image $r.image $local }}
  securityContext: {{- toYaml .Values.containerSecurityContext | nindent 4 }}
    # The postgres image runs as root by default, which the pod's runAsNonRoot refuses: its postgres user (999).
    runAsUser: 999
    runAsGroup: 999
  command: ["sh", "-c"]
  args:
    - >-
      psql -v ON_ERROR_STOP=1 -h {{ required "database.roles.host is required" $host | quote }}
      -p {{ ternary 5432 $r.port $local }}
      -U {{ ternary $l.user $r.adminUser $local | quote }} -d {{ ternary $l.database $r.database $local | quote }}
      -v app={{ ternary $l.appUser $r.appUser $local | quote }} -v pw="$POSTGRES_APP_PASSWORD"
      {{- if $dd }} -v dd={{ $dd | quote }} -v ddpw="$POSTGRES_DATADOG_PASSWORD"{{ end }}
      -f /db-roles/roles.sql
  env:
    {{- include "argus.secretEnv" (dict "ctx" . "secret" $secret "key" "POSTGRES_PASSWORD" "name" "PGPASSWORD") | nindent 4 }}
    {{- include "argus.secretEnv" (dict "ctx" . "secret" $secret "key" "POSTGRES_APP_PASSWORD") | nindent 4 }}
    {{- if $dd }}
    {{- include "argus.secretEnv" (dict "ctx" . "secret" $secret "key" "POSTGRES_DATADOG_PASSWORD") | nindent 4 }}
    {{- end }}
    {{- if not $local }}
    - name: PGSSLMODE
      value: {{ $r.sslmode | quote }}
    {{- end }}
  volumeMounts:
    - { name: db-roles, mountPath: /db-roles, readOnly: true }
{{- end }}
{{- end -}}

{{- /* Where a pod sends its telemetry: the Agent on its node. */}}
{{- define "argus.telemetryEnv" }}
{{- if .Values.datadog.enabled }}
- name: DD_AGENT_HOST
  valueFrom:
    fieldRef:
      fieldPath: status.hostIP
- name: DD_DOGSTATSD_PORT
  value: "8125"
- name: DD_TRACE_AGENT_PORT
  value: "8126"
{{- end }}
{{- end }}
