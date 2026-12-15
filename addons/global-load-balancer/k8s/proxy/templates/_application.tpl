{{/* Standalone Git files do not pass through Helm's values schema. Check all fields before interpolation. */}}
{{- define "glb.application" -}}
{{- if not (deepEqual (keys . | sortAlpha) (list "destinations" "healthPath" "host" "mode" "virtualIPRef" | sortAlpha)) }}{{ fail "invalid application fields" }}{{ end -}}
{{- if not (and (kindIs "string" .host) (le (len .host) 253) (regexMatch "^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?([.][a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$" .host)) }}{{ fail "invalid application hostname" }}{{ end -}}
{{- if not (regexMatch "^/[a-zA-Z0-9._/-]*$" .healthPath) }}{{ fail "invalid health path" }}{{ end -}}
{{- if not (has .mode (list "singleActive" "activeActive")) }}{{ fail "invalid routing mode" }}{{ end -}}
{{- if not (and (kindIs "map" .destinations) (gt (len .destinations) 0)) }}{{ fail "missing destinations" }}{{ end -}}
{{- range $weight := .destinations -}}
  {{- if not (and (regexMatch "^[0-9]{1,3}$" (toString $weight)) (ge (int $weight) 1) (le (int $weight) 256)) }}{{ fail "invalid backend weight" }}{{ end -}}
{{- end -}}
{{- end -}}
