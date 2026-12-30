{{/* The addresses of every balancer of every cluster, always in the same order. */}}
{{- define "peers" -}}
{{- $all := list -}}
{{- range .Values.clusters }}{{ $all = concat $all .peers }}{{ end -}}
{{- $every := append $all .Values.address -}}
{{- if ne (len $every) (len (uniq $every)) }}{{ fail "`address` and all `peers` must be different addresses" }}{{ end -}}
{{- toJson $all -}}
{{- end -}}

{{/* One balancer. Nobody takes the address back from one that works (`nopreempt`). */}}
{{- define "keepalived" -}}
# `hold.sh` writes 0 while the balancer beside it answers. Any other number gives the
# address away.
track_file balancer {
  file /run/keepalived/health
}

vrrp_instance applications {
  state BACKUP
  nopreempt
  interface net1
  virtual_router_id {{ int .root.Values.routerID }}
  priority {{ .priority }}
  advert_int 1

  unicast_src_ip {{ .own }}
  unicast_peer {
    {{- range without .peers .own }}
    {{ . }}
    {{- end }}
  }

  virtual_ipaddress {
    {{ .root.Values.address }}/32 dev net1
  }

  track_file {
    balancer weight 0
  }
}
{{ end -}}

{{/* No key of an application is here: TLS goes through to the cluster. */}}
{{- define "haproxy" -}}
global
  log stdout format raw local0 info
  maxconn 20000
  hard-stop-after 1h
  stats socket ipv4@127.0.0.1:8405 level user
  server-state-file /run/balancer/servers

defaults
  log global
  timeout connect 5s
  timeout client 1h
  timeout server 1h
  timeout check 5s
  load-server-state-from-file global

frontend alive
  bind :8404
  mode http
  timeout client 5s
  monitor-uri /
  monitor fail if { nbsrv(clusters) eq 0 }

frontend http
  bind :80
  mode http
  maxconn 500
  timeout client 10s
  http-request redirect scheme https code 301

# The limits leave room for the question whether the balancer works.
frontend https
  bind :443
  mode tcp
  maxconn 19000
  option tcplog
  tcp-request inspect-delay 5s
  tcp-request content accept if { req.ssl_hello_type 1 }
  tcp-request content reject
  {{- range .Values.applications }}
  use_backend {{ .host }} if { req.ssl_sni -i {{ .host }} }
  {{- end }}
  {{- range .Values.domains }}
  use_backend domain:{{ .domain }} if { req.ssl_sni -i -m end .{{ .domain }} }
  {{- end }}

# Nothing goes here. A balancer that reaches no cluster gives the address away.
backend clusters
  mode tcp
  default-server check inter 3s fall 2 rise 1
  {{- range $name, $cluster := .Values.clusters }}
  server {{ $name }} {{ $cluster.ingress }}:443
  {{- end }}

# A router of OpenShift answers 503 or 404 for a name that has no running application
# there. So only a cluster that has it gets its connections, and after a move the other
# one.
{{- range $app := .Values.applications }}

backend {{ $app.host }}
  mode tcp
  balance source
  option httpchk
  http-check send meth GET uri {{ $app.path | default "/" }} ver HTTP/1.1 hdr Host {{ $app.host }}
  http-check expect ! rstatus ^(404|5)
  {{- include "check" $app.host | nindent 2 }}
  {{- range $name, $cluster := $.Values.clusters }}
  server {{ $name }} {{ $cluster.ingress }}:443
  {{- end }}
{{- end }}
{{- if .Values.domains }}

# A gateway finds an application on whichever cluster it runs, and answers also when no
# copy runs. So the balancer only asks whether it has the certificate of the domain, and
# leaves the gateway of its own cluster only when it does not.
{{- end }}
{{- range $one := .Values.domains }}

backend domain:{{ $one.domain }}
  mode tcp
  {{- include "check" (print "balancer-check." $one.domain) | nindent 2 }}
  {{- range $name, $address := $one.gateways }}
  server {{ $name }} {{ $address }}:443{{ if ne $name $.Values.target.name }} backup{{ end }}
  {{- end }}
{{- end }}
{{ end -}}

{{/* Who answers a connection for this name with a certificate that is valid for it. */}}
{{- define "check" -}}
default-server check check-ssl check-sni {{ . }} verify required verifyhost {{ . }} ca-file /run/balancer/ca.crt inter 3s fastinter 1s fall 2 rise 2 on-marked-down shutdown-sessions
{{- end -}}
