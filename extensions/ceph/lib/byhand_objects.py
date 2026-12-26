"""The runbook for `StorageObject`: what a person types to get the same thing, with `ceph`, `rbd` and `radosgw-admin`.

Each page first looks whose the thing is, like `StorageObject/main.py` (CEPH-RESOURCES-85). Then come the steps of
`make` in the module of the kind. The commands run on the bootstrap host, because that one always has the key of the
administrator (CEPH-4).
"""

import json

from lib import filesystems, gateways, pools, shell
from lib.byhand import GIVE, Page, array, documents

# --- What the blocks share ------------------------------------------------------------------------

# The file `ceph.sh` has this too when a block can change something.
OWNER = """
# Whose is it? Most things in Ceph cannot carry a mark, so the cluster keeps a list.
# `entry` is the name of this thing in the list, and `mark` is yours.

claim() { # [ID]: ends the block when the thing with this ID belongs to somebody else
  # ID is JSON. Without it, nothing is there. "" stands for a thing that has none.
  local whose
  json ceph config-key dump "$entry" --format json > "$FILES/owners.json"
  whose=$(jq --raw-output --arg entry "$entry" --arg mark "$mark" --argjson id "${1:-null}" '
    (.[$entry] // "{}" | fromjson) as $kept
    | if $id == null then "new"
      elif $kept.mark != $mark then "others"
      elif $id == "" or $kept.id == $id then "yours"
      elif $kept.id == null then "new" else "others" end' "$FILES/owners.json")
  [ "$whose" != others ] || stop 'The cluster has it already, and it belongs to somebody else.'
  [ "$whose" = yours ] || note "$@"
}

note() { # [ID]: writes into the list that the thing is yours
  jq --null-input --compact-output --arg mark "$mark" --argjson id "${1:-null}" \\
    '{mark: $mark, id: $id} | with_entries(select(.value != null))' > "$FILES/entry.json"
  ceph config-key set "$entry" -i - < "$FILES/entry.json"
}

create() { # COMMAND...: makes the thing
  local code=0
  "$@" > "$FILES/answer" 2>&1 || code=$? # it can hold a key
  [[ $code != 124 && $code != 137 ]] || stop 'Ceph gave no answer in time. Paste this block again.'
  ! grep -q 'already exists' "$FILES/answer" || code=17 # Ceph can say this and still end with 0
  [ "$code" -ne 0 ] || return 0
  cp "$FILES/answer" "$PRIVATE/answer"
  refused "$code" "Ceph did not make it. To see why: less $PRIVATE/answer"
}

refused() { # CODE TEXT: ends the block after Ceph said no. 17 means that somebody else was faster.
  local there
  there=$(look)
  [ "$1" -eq 17 ] || [ -z "$there" ] || stop 'It is there, although the command failed. Paste this block again.'
  ceph config-key rm "$entry" # what has this name, or gets it later, is not yours
  stop "$2"
}
"""


class Object(Page):
    def __init__(self, call):
        cluster = call.objects["StorageCluster/" + call.spec["clusterRef"]]
        self.name = call.object["metadata"]["name"]
        super().__init__(call, first=cluster["spec"]["config"]["bootstrapMachineRef"], entry=shell.entry(call),
                         fsid=cluster["facts"]["clusterID"], mark=call.mark, name=self.name, option="")

    def change(self, title, run, functions="", **more):
        """An instruction that first looks whose the thing is."""
        return self.ceph(title, 'entry=%(entry)s mark="%(mark)s"\n\n' + run, OWNER + functions, **more)


def runbook(call):
    page, (create, check) = Object(call), KINDS[call.object["kind"]]
    instructions, outputs = (check(page), {}) if call.inputs["operation"] == "read" else create(page)
    return {"instructions": instructions, "outputs": outputs, "variables": page.variables, "programs": ["jq"]}


def word(value):
    """A value for the shell."""
    return '"%s"' % value if "$" in str(value) else str(value)


# --- Pools ----------------------------------------------------------------------------------------

POOL = """\
look() { # prints the number of the pool when it is there
  json ceph osd pool ls detail --format json | jq '.[] | select(.pool_name == "%(name)s").pool_id'
}
id=$(look)
claim "$id"
if [ -z "$id" ]; then
  create ceph osd pool create %(name)s 32 32 replicated %(options)s
  id=$(look)
  note "$id"
fi
%(settings)s%(enable)s
"""

POOL_CHECK = """\
%(rule)sjson ceph osd pool ls detail --format json > "$FILES/pools.json"
good=$(jq --argjson size %(size)s --argjson least %(least)s%(argument)s 'any(.[]; .pool_name == "%(name)s"
  and .size == $size and .min_size == $least%(condition)s
  and .application_metadata.%(use)s != null)' "$FILES/pools.json")
[ "$good" = true ] || stop 'The pool is not there, or its copies or its use are not as declared.'
"""

RULE = """\
rule=$(json ceph osd crush rule dump %s --format json | jq .rule_id)
""" % pools.STRETCH[2]


def create_pool(page):
    name, spec, protection = page.name, page.call.spec, pools.protection(page.call)
    use = pools.APPLICATIONS[spec["role"]]
    options = ([protection[2]] if protection[2] else []) + ["--autoscale_mode on"]
    enable = "inside rbd pool init %s" if use == "rbd" else "ceph osd pool application enable %s " + use
    return [page.change(
        "Create the pool", POOL, options=" ".join(options + (["--bulk"] if pools.is_bulk(spec) else [])),
        settings=protect(name, protection), enable=enable % name,
        about="It keeps several copies of its data, each one on another host. A pool of somebody else stays as it "
              "is.")], {"nativeName": name}


def protect(name, protection):
    """A new size can change the minimum too, so that one comes last."""
    size, least, rule = protection
    return "".join("ceph osd pool set %s %s %s\n" % (name, option, word(value)) for option, value in (
        ("crush_rule", rule), ("size", size), ("min_size", least)) if value)


def check_pool(page):
    size, least, rule = pools.protection(page.call)
    more = {"rule": RULE, "argument": ' --argjson rule "$rule"', "condition": " and .crush_rule == $rule"}
    return [page.ceph("Check the pool", POOL_CHECK, size=word(size), least=word(least),
                      use=pools.APPLICATIONS[page.call.spec["role"]], **(more if rule else dict.fromkeys(more, "")))]


# --- File systems ---------------------------------------------------------------------------------

FILE_SYSTEM = """\
look() { # prints the ID of the file system when it is there
  json ceph fs dump --format json | jq '.filesystems[] | select(.mdsmap.fs_name == "%(name)s").id'
}
id=$(look)
claim "$id"
if [ -z "$id" ]; then
  create ceph fs new %(name)s %(metadata)s %(data)s
  id=$(look)
  note "$id"
fi
ceph fs set %(name)s max_mds %(active)s
ceph fs set %(name)s standby_count_wanted %(standby)s
%(more)s"""

FILE_SYSTEM_CHECK = """\
serving() { # whether enough metadata servers work, and enough of them wait
  local found
  json ceph fs dump --format json > "$FILES/dump.json"
  found=$(jq --raw-output --argjson active %(active)s \\
    --argjson standby %(standby)s --from-file "$FILES/serving.jq" "$FILES/dump.json")
  [ "$found" = good ] || { echo "$found"; return 1; }
}
retry 900 serving
"""

# Like `filesystems._not_serving`.
SERVING = """\
# Prints `good`, or what is missing. The name of a metadata server begins with that of its service.
[.filesystems[] | select(.mdsmap.fs_name == "%(name)s").mdsmap.info[]] as $servers
| [$servers[] | select(.state == "up:active").rank] as $lead
| [$servers[] | select(.state == "up:standby-replay").rank] as $follow
| [.standbys[] | select(.name | startswith("%(name)s."))] as $wait
| if [range($active)] - $lead != [] then "a part of the file system has no active metadata server"
%(replay)s  elif ($wait | length) + ($follow | length) < $standby then "too few metadata servers wait"
  else "good" end
"""
REPLAY = """\
  elif [range($active)] - $follow != [] then "no metadata server follows an active one"
"""


def create_files(page):
    name, spec = page.name, page.call.spec
    active, standby, replay = filesystems.servers(spec)
    more = ["ceph fs set %s allow_standby_replay true\n" % name] if replay else []
    more += ["retry 300 ceph fs subvolumegroup create %s %s\n" % (name, group["name"])
             for group in spec.get("config", {}).get("subvolumeGroups", [])]
    return [page.change(
        "Create the file system", FILE_SYSTEM, metadata=spec["metadataPoolRef"], data=spec["defaultDataPoolRef"],
        active=word(active), standby=word(standby), more="".join(more),
        about="One pool keeps the files, and the other one their names and folders. A file system of somebody else "
              "stays as it is.")], {}


def check_files(page):
    active, standby, replay = filesystems.servers(page.call.spec)
    return [page.ceph(
        "Check the file system", FILE_SYSTEM_CHECK, active=word(active), standby=word(standby),
        about="Its metadata servers need some time until they work.",
        files={"serving.jq": SERVING % {"name": page.name, "replay": REPLAY if replay else ""}})]


# --- Gateways -------------------------------------------------------------------------------------

# CEPH-RESOURCES-22
KEY = """\
good=$(jq --raw-input --slurp 'test("\\\\A[A-Za-z0-9]{16}\\\\z")' "%s")
[ "$good" = true ] || stop 'The key for temporary credentials is not exactly 16 letters and digits.'
"""
PASSWORD = """\
good=$(jq --raw-input --slurp 'utf8bytelength < 1024 and test("\\\\A\\\\S(.*\\\\S)?\\\\z")' "%s")
[ "$good" = true ] ||
  stop 'The bind password of the directory is empty, too long, more than one line, or has a blank at an end.'
"""

ZONE_ID = """
zone_id() { json radosgw-admin zone get "${zone[@]}" | jq .id; } # the answer can also hold a key
"""

# In a stretch cluster (CEPH-RESOURCES-8).
BOTH_SITES = """
both_sites() { # POOL [OPTION]: the pool gets four copies, two at each site. One that is missing is made.
  grep -qxF -- "$1" "$FILES/pools" ||
    ceph osd pool create "$1" 32 32 replicated %(rule)s --autoscale_mode on "${@:2}"
  ceph osd pool set "$1" crush_rule %(rule)s
  ceph osd pool set "$1" size %(size)d
  ceph osd pool set "$1" min_size %(least)d
  ceph osd pool application enable "$1" rgw
}
""" % dict(zip(("size", "least", "rule"), pools.STRETCH))

ZONE = """\
%(secrets)s%(zone)s
json ceph osd pool ls detail --format json | jq --raw-output '.[].pool_name' > "$FILES/pools"
json ceph orch ls --format json | jq --raw-output '.[].service_name' > "$FILES/services" # it holds passwords
: > "$FILES/known"
# In a cluster without this pool, even the look would make it.
if grep -qxF .rgw.root "$FILES/pools"; then
  for kind in realm zonegroup zone; do
    json radosgw-admin "$kind" list | jq --raw-output --arg kind "$kind" '"\\($kind) \\(.[$kind + "s"][])"'
  done > "$FILES/known"
fi
known() { grep -qxF -- "$1" "$FILES/known"; } # 'KIND NAME'
own=$(printf '%%s\\n' "realm %(realm)s" "zonegroup %(group)s" "zone %(zone_name)s")
others=$(grep -vxF -- "$own" "$FILES/known") || [ $? -eq 1 ]
[ -z "$others" ] || stop "The cluster has a gateway of somebody else: $others"

id=''
if known "zone %(zone_name)s"; then
  id=$(zone_id)
elif [ -s "$FILES/known" ] || grep -qxF %(services)s "$FILES/services" ||
  grep -q "^%(zone_name)s[.]rgw[.]" "$FILES/pools"; then
  id='""' # only other parts of a gateway are there
fi
claim "$id"

%(root)sknown "realm %(realm)s" ||
  inside radosgw-admin realm create "--rgw-realm=%(realm)s" --default > /dev/null
known "zonegroup %(group)s" ||
  inside radosgw-admin zonegroup create "--rgw-realm=%(realm)s" "--rgw-zonegroup=%(group)s" \\
    --master --default > /dev/null
known "zone %(zone_name)s" || inside radosgw-admin zone create "${zone[@]}" --master --default > /dev/null
inside radosgw-admin zone placement modify "${zone[@]}" --placement-id=default-placement \\
  --data-pool=%(data)s "--index-pool=%(zone_name)s.rgw.buckets.index" \\
  "--data-extra-pool=%(zone_name)s.rgw.buckets.non-ec" > /dev/null
id=$(zone_id)
note "$id"
%(buckets)sinside radosgw-admin period update --commit "--rgw-realm=%(realm)s" > /dev/null
"""
ROOT = """\
both_sites .rgw.root --yes-i-really-mean-it # Ceph makes no pool with such a name without this option
"""
# The gateway makes these two only with the first bucket.
BUCKETS = """\
both_sites "%(zone_name)s.rgw.buckets.index"
both_sites "%(zone_name)s.rgw.buckets.non-ec"
"""

START = """\
%(zone)s
running() { # whether the gateway and its ingress run as many daemons as they want
  local short
  json ceph orch ls --refresh --format json > "$FILES/services.json" # it holds passwords
  short=$(jq --raw-output '("%(rgw)s", "%(ingress)s") as $name
    | ([.[] | select(.service_name == $name).status][0] // {running: 0, size: 1})
    | select(.running < ([.size, 1] | max))
    | "\\($name) runs \\(.running) of \\(.size) daemons"' "$FILES/services.json")
  [ -z "$short" ] || { echo "$short"; return 1; }
}

early='The block before this one did not end with "ok". Paste that one again first.'
id=$(zone_id) || stop "$early"
claim "$id"
whole=$(json radosgw-admin period get "--rgw-realm=%(realm)s" |
  jq --argjson id "$id" '.master_zone == $id')
[ "$whole" = true ] || stop "$early"
give "$FILES/gateway.yaml" %(rgw)s %(ingress)s
retry 900 running
%(pools)s"""
# The gateway made the others itself.
EVERY = """\
json ceph osd pool ls detail --format json | jq --raw-output '.[].pool_name' > "$FILES/pools"
grep -E "^([.]rgw[.]root$|%(zone_name)s[.]rgw[.])" "$FILES/pools" > "$FILES/own"
while read -r -u 3 pool; do both_sites "$pool"; done 3< "$FILES/own"
"""

CONFIGURED = """\
configured() { # whether each running gateway has its options. cephadm ignores one that it does not know.
  local daemon missing
  json ceph orch ps --format json > "$FILES/all.json"
  jq --raw-output '.[] | select(.service_name == "%(rgw)s" and .status == 1).daemon_id' \\
    "$FILES/all.json" > "$FILES/daemons"
  [ -s "$FILES/daemons" ] || { echo 'no gateway runs'; return 1; }
  while read -r -u 3 daemon; do
    json ceph config show "client.rgw.$daemon" --format json > "$FILES/real.json" # it holds a key
    missing=$(jq --raw-output --slurpfile wanted "$FILES/options.json" '
      (map({(.name): .value}) | add) as $real
      | $wanted[0] | to_entries[] | select(.value != $real[.key]).key' "$FILES/real.json")
    [ -z "$missing" ] || { echo "the gateway $daemon does not have ${missing//$'\\n'/, }"; return 1; }
  done 3< "$FILES/daemons"
}
retry 300 configured

"""

# Like `s3.check_endpoint`.
ANSWERS = """\
address="%(address)s"
answers() { # whether the first host finds the gateway at its name, with a valid certificate
  local found trust=()
  found=$(on %(first)s getent ahosts "%(host)s") || found=''
  found=$(awk '{ print $1 }' <<< "$found" | sort -u)
  [ "$found" = "${address%%/*}" ] ||
    { echo "the name of the gateway leads to ${found:-no address} and not to its virtual IP"; return 1; }
  # Without an authority of its own, the certificate must be good for the system.
  [ ! -s "%(authority)s" ] || trust=(--cacert /dev/stdin)
  on %(first)s curl --silent --show-error --fail --noproxy '*' --max-time 20 --output /dev/null \\
    "${trust[@]}" "%(url)s/" < "%(authority)s"
}
retry 300 answers
"""


def zone(page, spec):
    """The words for the zone of a gateway. A user and a bucket have it from their gateway."""
    config = spec["config"]
    return {"zone": array("zone", map(word, gateways.flags(spec))), "realm": config["realm"],
            "group": config["zoneGroup"], "zone_name": config["zone"]}


def create_gateway(page):
    call, config, (ingress, rgw) = page.call, page.call.spec["config"], gateways.services_of(page.call)
    found, stretch = gateways.documents_of(call), "stretch" in shell.cluster(call)
    words, functions = zone(page, call.spec), ZONE_ID + (BOTH_SITES if stretch else "")
    secrets = KEY % call.secret_file(config["sts"]["keyRef"]) if "sts" in config else ""
    if "ldap" in call.spec.get("authentication", {}):
        secrets += PASSWORD % call.secret_file(call.spec["authentication"]["ldap"]["bindPasswordRef"])
    url = "https://%s:%s" % (call.object["facts"]["endpoint"], found[1]["spec"]["frontend_port"])
    return [
        page.change(
            "Make the zone of the gateway", ZONE, functions, secrets=secrets and secrets + "\n",
            services="-e %s -e %s" % (rgw, ingress), data=config["pools"]["dataPoolRef"],
            root=ROOT if stretch else "", buckets=BUCKETS % words if stretch else "",
            about="A gateway belongs to a zone, in a zone group and a realm. They come first, because a gateway that "
                  "finds none makes some of its own.", **words),
        page.change(
            "Start the gateway", START, functions + GIVE, rgw=rgw, ingress=ingress,
            pools=EVERY % words if stretch else "",
            about="The ingress stands in front of the gateway: it has the virtual IP and the certificate. Both take "
                  "some minutes.", files={"gateway.yaml": documents(found)}, **words),
    ], {"tls": True, "port": found[1]["spec"]["frontend_port"], "objectGateway": url}


def check_gateway(page):
    call, (rgw, ingress) = page.call, gateways.documents_of(page.call)
    options, name = rgw["spec"].get("config"), call.object["facts"]["endpoint"]
    block = page.ceph if options else page.block
    return [block(
        "Check the gateway", (CONFIGURED if options else "") + ANSWERS,
        rgw=gateways.service_name(rgw), host=name, address=ingress["spec"]["virtual_ip"],
        url="https://%s:%s" % (name, ingress["spec"]["frontend_port"]),
        authority=call.secret_file(call.spec["config"]["certificateRef"], "ca.crt"),
        about="The first host asks it like a client: by its name, and with its certificate.",
        files={"options.json": json.dumps(options, indent=1)} if options else None)]


# --- Users and buckets ----------------------------------------------------------------------------

USER = """\
%(zone)s
look() { # prints "" when the user is there. Ceph gives a user no ID.
  json radosgw-admin user list "${zone[@]}" | jq 'if any(.[]; . == "%(name)s") then "" else empty end'
}
id=$(look)
claim "$id"
[ -n "$id" ] ||
  create inside radosgw-admin user create --uid=%(name)s --display-name=%(name)s "${zone[@]}"

json radosgw-admin user info --uid=%(name)s "${zone[@]}" > "$FILES/user.json"
keys=$(jq '.keys | length' "$FILES/user.json")
[ "$keys" = 1 ] || stop "The user has $keys key pairs instead of one."
jq --join-output '.keys[0].access_key' "$FILES/user.json" > "%(username)s"
jq --join-output '.keys[0].secret_key' "$FILES/user.json" > "%(password)s"
"""

USER_CHECK = """\
%(zone)s
json radosgw-admin user info --uid=%(name)s "${zone[@]}" > "$FILES/user.json"
good=$(jq --rawfile name "%(username)s" \\
  --rawfile key "%(password)s" \\
  'any(.keys[]; .access_key == $name and .secret_key == $key)' "$FILES/user.json")
[ "$good" = true ] || stop 'The key pair that you have is not one of this user.'
"""

BUCKET = """\
%(zone)s
look() { # prints the ID of the bucket when it is there
  local there
  there=$(json radosgw-admin bucket list "${zone[@]}" | jq 'any(.[]; . == "%(name)s")')
  [ "$there" = false ] || json radosgw-admin bucket stats --bucket=%(name)s "${zone[@]}" | jq .id
}

# The SHA-256 of a request without content.
empty=%(empty)s
ask() { # asks a running gateway for the bucket, with the key pair of the owner
  local daemon host port answer reason
  daemon=$(json ceph orch ps --format json | jq --raw-output '
    [.[] | select(.service_name == "%(service)s" and .status == 1) | "\\(.hostname) \\(.ports[0])"][0] // ""')
  [ -n "$daemon" ] || { echo 'no gateway runs'; return 1; }
  read -r host port <<< "$daemon"
  json radosgw-admin user info --uid=%(owner)s "${zone[@]}" |
    jq --raw-output '.keys[0] | "\\(.access_key):\\(.secret_key)" | "user = " + @json' > "$FILES/login"
  # Not each release of curl signs the same. With these two headers, all sign what a gateway expects.
  answer=$(on %(first)s curl --config - --silent --show-error --noproxy '*' --max-time 60 \\
    --aws-sigv4 "aws:amz:%(group)s:s3" \\
    --header "Host: $host" --header "x-amz-content-sha256: $empty" \\
    --request PUT --write-out '\\n%%{http_code}' "http://$host:$port/%(name)s" < "$FILES/login")
  reason=$(sed -nE 's#.*<Code>([A-Za-z]+)</Code>.*#\\1#p' <<< "$answer")
  answer=${answer##*$'\\n'}
  case $answer in
    200) ;;
    409) refused 17 "The gateway refuses the bucket: $answer $reason" ;;
    4??) refused 1 "The gateway refuses the bucket: $answer $reason" ;;
    *) echo "the gateway gives the status $answer"; return 1 ;;
  esac
}

id=$(look)
claim "$id"
if [ -z "$id" ]; then
  retry 300 ask
  id=$(look)
  note "$id"
fi
"""
EMPTY = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

BUCKET_CHECK = """\
%(zone)s
owner=$(json radosgw-admin bucket stats --bucket=%(name)s "${zone[@]}" | jq --raw-output .owner)
[ "$owner" = %(owner)s ] || stop "The bucket belongs to another user: $owner"
"""


def create_user(page):
    makes = [page.prefix + "_ACCESS_KEY_" + part for part in ("USERNAME", "PASSWORD")]
    pair = dict(zip(("username", "password"), ("${%s_FILE}" % name for name in makes)))
    return [page.change(
        "Create the user", USER, makes=makes, **pair, **zone(page, gateways.of(page.call)),
        about="Ceph makes the key pair of the user, and `bootwright` keeps it for you.")], {"access-key": pair}


def check_user(page):
    return [page.ceph("Check the user", USER_CHECK, **page.call.record["access-key"],
                      **zone(page, gateways.of(page.call)))]


def create_bucket(page):
    return [page.change(
        "Create the bucket", BUCKET, owner=page.call.spec["ownerRef"], empty=EMPTY,
        service=gateways.of(page.call)["config"]["serviceRef"], **zone(page, gateways.of(page.call)),
        about="Only a signed request to the gateway makes a bucket. The block gets the key pair of the owner from "
              "Ceph and shows it nowhere.")], {}


def check_bucket(page):
    return [page.ceph("Check the bucket", BUCKET_CHECK, owner=page.call.spec["ownerRef"],
                      **zone(page, gateways.of(page.call)))]


KINDS = {"StoragePool": (create_pool, check_pool), "FileSystem": (create_files, check_files),
         "ObjectGateway": (create_gateway, check_gateway), "ObjectUser": (create_user, check_user),
         "Bucket": (create_bucket, check_bucket)}
