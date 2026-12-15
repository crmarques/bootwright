{{- define "glb.image" -}}
{{- printf "%s:%s@%s" .repository .version .digest -}}
{{- end -}}
