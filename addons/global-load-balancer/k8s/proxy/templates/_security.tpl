{{- define "glb.security" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
runAsUser: {{ ternary 10001 0 (eq . "NET_BIND_SERVICE") }}

capabilities:
  drop:
    - ALL

  add:
    - {{ . }}
    {{- if eq . "NET_ADMIN" }}
    - NET_RAW
    {{- end }}
{{- end -}}
