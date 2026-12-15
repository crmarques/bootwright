{{- define "glb.router" -}}
{{- $self := .node -}}
{{- $net := .net -}}
{{- $d := .values.distribution -}}
track_file local_proxy {
    file /run/proxy-health
    weight 0
}
{{ range $name, $vip := $net.virtualIPs }}
{{- $entry := get $.plan (printf "%s/%s" $.name $name) }}
vrrp_instance vip_{{ $name }} {
    state BACKUP
    interface net1
    version 3
    virtual_router_id {{ $entry.id }}
    priority {{ get $entry.priorities $self }}
    advert_int 1
    {{- if eq $d.rebalance "manual" }}
    nopreempt
    {{- else if eq $d.rebalance "delayed" }}
    preempt_delay {{ add (int $d.delaySeconds) (mod $entry.id 30) }}
    {{- end }}
    unicast_src_ip {{ $.address }}
    check_unicast_src
    unicast_peer {
    {{- range $site := $.values.sites }}
    {{- range $node, $ips := $site.nodes }}
    {{- if ne $node $self }}
        {{ get $ips $.name }}
    {{- end }}
    {{- end }}
    {{- end }}
    }
    {{- $dev := get $.interfaces (default "" $vip.networkRef) }}
    {{- if $vip.networkRef }}
    track_interface {
        {{ $dev }}
    }
    {{- end }}
    virtual_ipaddress {
        {{ $vip.address }}/32 dev {{ $dev }}
    }
    track_file {
        local_proxy
    }
}
{{ end -}}
{{- end -}}

{{- define "glb.proxy" -}}
{{- $apps := .apps -}}
{{- $net := .net -}}
{{- $hosts := dict -}}
global
    log stdout format raw local0
    maxconn 10000
    hard-stop-after 60s
    server-state-file /run/initial-state
defaults
    mode tcp
    log global
    option tcplog
    timeout connect 5s
    timeout client 1m
    timeout server 1m
    timeout check 3s
frontend local
    bind 127.0.0.1:8404
    mode http
    option httplog
    http-request return status 200 if { path /live }
    http-request deny
{{- if $net.monitoring }}
frontend metrics
    bind "${POD_IP}:8405"
    mode http
    option httplog
    http-request use-service prometheus-exporter if { path /metrics }
    http-request deny
{{- end }}
frontend tls
    bind 0.0.0.0:443
    tcp-request inspect-delay 5s
    tcp-request content accept if { req.ssl_hello_type 1 }
    tcp-request content reject if WAIT_END
{{- range $name, $app := $apps }}
    {{- $vip := required "unknown application virtualIPRef" (get $net.virtualIPs $app.virtualIPRef) }}
    {{- if hasKey $hosts $app.host }}{{ fail "duplicate application hostname" }}{{ end }}
    {{- $_ := set $hosts $app.host true }}
    use_backend app_{{ $name }} if { dst {{ $vip.address }} } { req.ssl_sni -i {{ $app.host }} }
{{- end }}
{{- range $i, $name := keys ($apps | default dict) | sortAlpha }}
{{- $app := get $apps $name }}
backend app_{{ $name }}
    id {{ add 101 $i }}
    load-server-state-from-file global
    {{- if eq $app.mode "singleActive" }}
    tcp-request content reject unless { nbsrv(app_{{ $name }}) eq 1 }
    {{- end }}
    balance roundrobin
    option httpchk
    http-check send meth GET uri {{ $app.healthPath }} ver HTTP/1.1 hdr Host {{ $app.host }}
    http-check expect status 200
    default-server inter 3s fall 3 rise 3 on-marked-down shutdown-sessions
    {{- range $site, $weight := $app.destinations }}
    {{- $dest := required "unknown application destination" (get $.values.sites $site) }}
    server {{ $site }} {{ $dest.ingress }}:443 weight {{ $weight }} check check-ssl check-sni {{ $app.host }} verify required verifyhost {{ $app.host }} ca-file /trust/ca-bundle.crt
    {{- end }}
{{- end }}
{{- end -}}

{{/* HAProxy server state v1. Operational state 0 starts stopped. Check status
     1 (initializing), health 0 and flags 6 enable checks before admission. */}}
{{- define "glb.initialState" -}}
1
{{- range $i, $name := keys (.apps | default dict) | sortAlpha }}
{{- $app := get $.apps $name }}
{{- range $j, $site := keys $app.destinations | sortAlpha }}
{{- $weight := get $app.destinations $site }}
{{ add 101 $i }} app_{{ $name }} {{ add 1 $j }} {{ $site }} {{ (get $.sites $site).ingress }} 0 0 {{ $weight }} {{ $weight }} 0 1 0 0 6 0 1 0 - 443 -
{{- end }}
{{- end }}
{{- end -}}
