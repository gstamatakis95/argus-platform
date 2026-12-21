{{/* Names, labels and the shared environment of the Python pods. */}}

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

{{- define "argus.accessImage" -}}
{{- $i := .Values.images.access -}}
{{- required "images.access.repository is required" $i.repository }}:{{ required "images.access.tag is required" $i.tag }}
{{- end -}}

{{/* The access Service URL the app's AccessGate calls (ARGUS_ACCESS_URL), or "" when access is off. */}}
{{- define "argus.accessUrl" -}}
{{- if .Values.access.enabled -}}http://{{ .Release.Name }}-access:{{ .Values.access.port }}{{- end -}}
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
      name: {{ .ctx.Values.secrets.name }}
      key: {{ .key }}
      optional: {{ .optional | default false }}
{{- end -}}

{{/* The environment of every Python pod (app, relay, worker, migrate): (dict "ctx" . "service" "argus-api") */}}
{{- define "argus.pythonEnv" -}}
{{- $ctx := .ctx -}}
- name: ARGUS_ENV
  value: {{ $ctx.Values.env | quote }}
- name: DD_ENV
  value: {{ $ctx.Values.env | quote }}
- name: DD_SERVICE
  value: {{ .service | quote }}
- name: DD_VERSION
  value: {{ $ctx.Chart.AppVersion | quote }}
{{- range $k, $v := $ctx.Values.config }}
- name: {{ $k }}
  value: {{ $v | quote }}
{{- end }}
- name: ARGUS_UPLOADS_BUCKET
  value: {{ include "argus.uploadsBucket" $ctx | quote }}
{{- with include "argus.accessUrl" $ctx }}
- name: ARGUS_ACCESS_URL
  value: {{ . | quote }}
{{- end }}
{{ include "argus.secretEnv" (dict "ctx" $ctx "key" "ARGUS_ORIGIN_SHARED_SECRET") }}
{{ include "argus.secretEnv" (dict "ctx" $ctx "key" "ARGUS_API_TOKEN" "optional" true) }}
{{ include "argus.secretEnv" (dict "ctx" $ctx "key" "ARGUS_WIKI_CONTACT" "optional" true) }}
{{ include "argus.secretEnv" (dict "ctx" $ctx "key" "ANTHROPIC_API_KEY" "optional" true) }}
{{- if $ctx.Values.local.enabled }}
{{- /* The app's own role (local.postgres.appUser): no SUPERUSER, no BYPASSRLS, so row-level security applies.
     The admin role (local.postgres.user) reaches only the migrate Job's db-roles init container. */}}
{{ include "argus.secretEnv" (dict "ctx" $ctx "key" "POSTGRES_APP_PASSWORD") }}
- name: ONTOSVC_DATABASE_URL
  value: "postgresql://{{ $ctx.Values.local.postgres.appUser }}:$(POSTGRES_APP_PASSWORD)@{{ $ctx.Release.Name }}-postgres:5432/{{ $ctx.Values.local.postgres.database }}"
- name: ONTOSVC_SEARCH_URL
  value: "opensearch+http://{{ $ctx.Release.Name }}-opensearch:9200"
# SeaweedFS stands in for R2/S3: the standard AWS SDK variables, so boto3 needs no Argus-specific setting.
- name: AWS_ENDPOINT_URL_S3
  value: "http://{{ $ctx.Release.Name }}-seaweedfs:8333"
- name: AWS_REGION
  value: us-east-1
{{ include "argus.secretEnv" (dict "ctx" $ctx "key" "S3_ACCESS_KEY_ID" "name" "AWS_ACCESS_KEY_ID") }}
{{ include "argus.secretEnv" (dict "ctx" $ctx "key" "S3_SECRET_ACCESS_KEY" "name" "AWS_SECRET_ACCESS_KEY") }}
{{- else }}
{{ include "argus.secretEnv" (dict "ctx" $ctx "key" "ONTOSVC_DATABASE_URL") }}
{{ include "argus.secretEnv" (dict "ctx" $ctx "key" "ONTOSVC_SEARCH_URL") }}
{{- end }}
{{- if $ctx.Values.datadog.enabled }}
- name: ARGUS_TELEMETRY
  value: datadog
- name: DD_AGENT_HOST
  valueFrom:
    fieldRef:
      fieldPath: status.hostIP
- name: DD_DOGSTATSD_PORT
  value: "8125"
- name: DD_TRACE_AGENT_PORT
  value: "8126"
- name: DD_LOGS_INJECTION
  value: "true"
{{- end }}
{{- with $ctx.Values.extraEnv }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{/* Volumes for the Python pods: a writable state dir and /tmp on a read-only root filesystem. */}}
{{- define "argus.pythonVolumeMounts" -}}
- name: state
  mountPath: /var/lib/argus
- name: tmp
  mountPath: /tmp
{{- end -}}
{{- define "argus.pythonVolumes" -}}
- name: state
  emptyDir: {}
- name: tmp
  emptyDir: {}
{{- end -}}

{{/* With the local dependencies: wait until Postgres and OpenSearch accept connections. */}}
{{- define "argus.waitForDeps" -}}
{{- if .Values.local.enabled }}
- name: wait-for-deps
  image: {{ include "argus.appImage" . }}
  imagePullPolicy: {{ .Values.images.app.pullPolicy }}
  securityContext: {{- toYaml .Values.containerSecurityContext | nindent 4 }}
  command: ["python", "-c"]
  args:
    - |
      import socket, sys, time, urllib.request
      def postgres():
          socket.create_connection(("{{ .Release.Name }}-postgres", 5432), timeout=2).close()
      def opensearch():
          url = "http://{{ .Release.Name }}-opensearch:9200/_cluster/health?wait_for_status=yellow&timeout=2s"
          with urllib.request.urlopen(url, timeout=5) as r:
              assert r.status == 200
      for check in (postgres, opensearch):
          for _ in range(300):
              try:
                  check()
                  print(check.__name__, "is up", flush=True)
                  break
              except Exception:
                  time.sleep(2)
          else:
              sys.exit(f"{check.__name__} did not come up")
  resources:
    requests: { cpu: 10m, memory: 32Mi }
    limits: { memory: 128Mi }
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


{{/* Local only: create or update the app's Postgres role as the admin role, before migrate runs as the app. */}}
{{- define "argus.dbRoles" -}}
{{- if .Values.local.enabled }}
{{- $l := .Values.local.postgres }}
- name: db-roles
  image: {{ $l.image }}
  securityContext: {{- toYaml .Values.containerSecurityContext | nindent 4 }}
    # The postgres image runs as root by default, which the pod's runAsNonRoot refuses: its postgres user (999).
    runAsUser: 999
    runAsGroup: 999
  command: ["sh", "-c"]
  args:
    - >-
      psql -v ON_ERROR_STOP=1 -h {{ .Release.Name }}-postgres -U {{ $l.user | quote }} -d {{ $l.database | quote }}
      -v app={{ $l.appUser | quote }} -v pw="$POSTGRES_APP_PASSWORD" -f /db-roles/roles.sql
  env:
    {{- include "argus.secretEnv" (dict "ctx" . "key" "POSTGRES_PASSWORD" "name" "PGPASSWORD") | nindent 4 }}
    {{- include "argus.secretEnv" (dict "ctx" . "key" "POSTGRES_APP_PASSWORD") | nindent 4 }}
  volumeMounts:
    - { name: db-roles, mountPath: /db-roles, readOnly: true }
{{- end }}
{{- end -}}
