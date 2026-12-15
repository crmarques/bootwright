{{/* Validate before emitting any objects. All ordering uses logical names, never discovery order. */}}
{{- define "glb.ip" -}}
{{- $v := 0 -}}
{{- if ne (len (splitList "." .)) 4 }}{{ fail "expected an IPv4 address" }}{{ end -}}
{{- range splitList "." . -}}
  {{- if or (not (regexMatch "^(0|[1-9][0-9]{0,2})$" .)) (gt (int .) 255) }}{{ fail "invalid IPv4 octet" }}{{ end -}}
  {{- $v = add (mul $v 256) (int .) -}}
{{- end -}}
{{- $v -}}
{{- end -}}

{{- define "glb.unicast" -}}
{{- if regexMatch "^(0[.]|127[.]|169[.]254[.]|22[4-9][.]|2[34][0-9][.]|25[0-5][.])" . }}{{ fail "expected a routable unicast address" }}{{ end -}}
{{- end -}}

{{- define "glb.reserve" -}}
{{- include "glb.unicast" .address -}}
{{- $v := int64 (include "glb.ip" .address) -}}
{{- if or (le $v .base) (ge $v .end) (hasKey .used .address) -}}
  {{- fail (printf "duplicate or unusable GLB address %s" .address) -}}
{{- end -}}
{{- $_ := set .used .address true -}}
{{- end -}}

{{- define "glb.plan" -}}
{{- $v := .values -}}
{{- $sites := $v.sites -}}
{{- $plan := .plan -}}
{{- if not (hasKey $sites $v.target.name) }}{{ fail "target not enrolled in GLB" }}{{ end -}}
{{- $used := dict -}}
{{- $bridges := dict -}}
{{- $subnets := list -}}
{{- $nodes := dict -}}
{{- $nodeLoads := dict -}}
{{- $siteLoads := dict -}}
{{- $survivorLoads := dict -}}
{{- $queue := dict -}}
{{- range $site, $s := $sites -}}
  {{- include "glb.unicast" $s.ingress -}}
  {{- if hasKey $used $s.ingress }}{{ fail "each cluster needs a distinct ingress" }}{{ end -}}
  {{- $_ := set $used $s.ingress true -}}
  {{- $_ := set $siteLoads $site 0 -}}
  {{- range $node, $addrs := $s.nodes -}}
    {{- if or (gt (len $node) 240) (hasKey $nodes $node) (ne (len $addrs) (len $v.networks)) }}{{ fail "use distinct node names with one address per network" }}{{ end -}}
    {{- $_ := set $nodes $node $site -}}
    {{- $_ := set $nodeLoads $node 0 -}}
    {{- $_ := set $survivorLoads $node 0 -}}
  {{- end -}}
{{- end -}}
{{- range $name, $net := $v.networks -}}
  {{- $links := dict "" $net -}}
  {{- $ranges := dict -}}
  {{- $claimed := dict -}}
  {{- range $ref, $segment := $net.vipNetworks -}}
    {{- $_ := set $links $ref $segment -}}
  {{- end -}}
  {{- range $ref, $link := $links -}}
    {{- if $link.localnet -}}
      {{- if or $ref (eq $link.bridge "br-int") (ne (eq $link.bridge "br-ex") (default false $link.sharedIngressSubnet)) }}{{ fail "use br-ex only for a shared machine localnet" }}{{ end -}}
    {{- else if has $link.bridge (list "br-ex" "br-int") }}{{ fail "use a dedicated Linux bridge or an explicit machine localnet" }}{{ end -}}
    {{- if hasKey $bridges $link.bridge }}{{ fail "use a dedicated VLAN bridge per network" }}{{ end -}}
    {{- $_ := set $bridges $link.bridge true -}}
    {{- $cidr := splitList "/" $link.cidr -}}
    {{- $base := int64 (include "glb.ip" (first $cidr)) -}}
    {{- $size := int64 1 -}}
    {{- range until (int (sub 32 (int (last $cidr)))) }}{{ $size = mul $size 2 }}{{ end -}}
    {{- $end := sub (add $base $size) 1 -}}
    {{- if or (ne (mod $base $size) (int64 0)) (eq $base (int64 0)) (ge $end (int64 3758096384)) }}{{ fail "invalid unicast subnet" }}{{ end -}}
    {{- range $subnets }}{{ if and (le .base $end) (ge .end $base) }}{{ fail "overlapping GLB networks" }}{{ end }}{{ end -}}
    {{- range $site := $sites -}}
      {{- $ingress := int64 (include "glb.ip" $site.ingress) -}}
      {{- if $link.sharedIngressSubnet -}}
        {{- if or (le $ingress $base) (ge $ingress $end) }}{{ fail "sharedIngressSubnet requires both ingress addresses inside the frontend subnet" }}{{ end -}}
      {{- else if and (ge $ingress $base) (le $ingress $end) -}}
        {{- fail "keep backend ingress outside the frontend subnets unless sharedIngressSubnet is enabled" -}}
      {{- end -}}
    {{- end -}}
    {{- $reservation := dict "base" $base "end" $end "used" $used "address" $link.gateway -}}
    {{- $subnets = append $subnets $reservation -}}
    {{- include "glb.reserve" $reservation -}}
    {{- $_ := set $ranges $ref $reservation -}}
  {{- end -}}
  {{- $reservation := get $ranges "" -}}
  {{- range $site, $s := $sites -}}
    {{- range $node, $addrs := $s.nodes -}}
      {{- $address := required "missing participant address" (get $addrs $name) -}}
      {{- include "glb.reserve" (set $reservation "address" $address) -}}
    {{- end -}}
  {{- end -}}
  {{- $ids := dict -}}
  {{- range $vip, $cfg := $net.virtualIPs -}}
    {{- $ref := default "" $cfg.networkRef -}}
    {{- if not (hasKey $ranges $ref) }}{{ fail "unknown VIP networkRef" }}{{ end -}}
    {{- $_ := set $claimed $ref true -}}
    {{- include "glb.reserve" (set (get $ranges $ref) "address" $cfg.address) -}}
    {{- $key := printf "%s/%s" $name $vip -}}
    {{- $id := int (default (add 1 (mod (int64 (adler32sum (printf "%s/%s" $v.target.bindingName $key))) 255)) $cfg.routerID) -}}
    {{- if hasKey $ids (toString $id) }}{{ fail "VRID collision on one network, set a distinct routerID" }}{{ end -}}
    {{- $_ := set $ids (toString $id) true -}}
    {{- $weight := int (default 1 $cfg.weight) -}}
    {{- if and $cfg.weight (ne $v.distribution.policy "weighted") }}{{ fail "VIP weights require weighted distribution" }}{{ end -}}
    {{- $job := dict "id" $id "key" $key "weight" $weight "order" $cfg.order -}}
    {{- $_ := set $queue (printf "%05d-%s" (sub 10000 $weight) $key) $job -}}
  {{- end -}}
  {{- range $ref, $_ := $net.vipNetworks -}}
    {{- if not (hasKey $claimed $ref) }}{{ fail "unused VIP network" }}{{ end -}}
  {{- end -}}
{{- end -}}

{{/* Largest weights first. Each site's independent survivor schedule covers loss of its peer. */}}
{{- range $job := $queue -}}
  {{- if eq $v.distribution.policy "manual" -}}
    {{- $order := required "manual placement needs a complete order for each VIP" $job.order -}}
    {{- if not (deepEqual (sortAlpha $order) (sortAlpha (keys $nodes))) }}{{ fail "order must name every participant exactly once" }}{{ end -}}
  {{- else -}}
    {{- if $job.order }}{{ fail "explicit order requires manual distribution" }}{{ end -}}
    {{- $choices := dict -}}
    {{- range $node, $site := $nodes -}}
      {{- $key := printf "%09d/%09d/%s" (get $nodeLoads $node) (get $siteLoads $site) $node -}}
      {{- $_ := set $choices $key $node -}}
    {{- end -}}
    {{- $owner := get $choices (first (sortAlpha (keys $choices))) -}}
    {{- $primary := get $nodes $owner -}}
    {{- $_ := set $siteLoads $primary (add (get $siteLoads $primary) $job.weight) -}}
    {{- $_ := set $nodeLoads $owner (add (get $nodeLoads $owner) $job.weight) -}}
    {{- $_ := set $job "owner" $owner -}}
    {{- $_ := set $survivorLoads $owner (get $nodeLoads $owner) -}}
  {{- end -}}
{{- end -}}

{{/* Only rank backups after accounting for all surviving primaries. */}}
{{- range $job := $queue -}}
  {{- $order := $job.order -}}
  {{- if $job.owner -}}
    {{- $owner := $job.owner -}}
    {{- $primary := get $nodes $owner -}}
    {{- $local := dict -}}
    {{- $remote := dict -}}
    {{- range $node, $site := $nodes -}}
      {{- if ne $node $owner -}}
        {{- $loads := ternary $nodeLoads $survivorLoads (eq $site $primary) -}}
        {{- $key := printf "%09d/%s/%s" (get $loads $node) (sha256sum (cat $job.key $node)) $node -}}
        {{- $_ := set (ternary $local $remote (eq $site $primary)) $key $node -}}
      {{- end -}}
    {{- end -}}
    {{- $backup := get $remote (first (sortAlpha (keys $remote))) -}}
    {{- $_ := set $survivorLoads $backup (add (get $survivorLoads $backup) $job.weight) -}}
    {{- $order = list $owner -}}
    {{- range $node := $local }}{{ $order = append $order $node }}{{ end -}}
    {{- range $node := $remote }}{{ $order = append $order $node }}{{ end -}}
  {{- end -}}
  {{- $priorities := dict -}}
  {{- range $i, $node := $order }}{{ $_ := set $priorities $node (sub 240 (mul $i (div 220 (len $order)))) }}{{ end -}}
  {{- $_ := set $plan $job.key (dict "priorities" $priorities "id" $job.id) -}}
{{- end -}}
{{- end -}}
