# shellcheck shell=bash
# The functions that the pages of this runbook use. README.md says when to read them into a new bash:
#
#     source functions.sh
#
# The value of a secret NAME is only in a private file in memory, and $NAME_FILE is its path. These files go when the
# shell ends. What a page makes for a later page is in the folder $WORK. It stays, so you can go on in a new shell.

[ -n "${BASH_VERSION-}" ] || { echo 'These functions need bash. Start it with: bash' >&2; return 1; }

# An alias such as `cp -i`, or a `!` in a text, must not change what you paste.
shopt -u expand_aliases
set +H
export LC_ALL=C.UTF-8

RUNBOOK=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
[[ ${PRIVATE-} == */runbook.* && -d $PRIVATE ]] || PRIVATE=$(mktemp -d "${XDG_RUNTIME_DIR:-/dev/shm}/runbook.XXXXXX") || return 1
trap 'rm -rf -- "$PRIVATE"' EXIT
declare -gA runbook_secret=() runbook_optional=() runbook_later=() runbook_machine=()
runbook_programs=() runbook_proxy=() runbook_remote=()

# --- For the start block of README.md -------------------------------------------------------------------------------

context() { # NAME ID [COMMIT]: the context of Bootwright that holds the secrets. Its id marks everything that the pages make.
  # shellcheck disable=SC2034 # the pages use OWNER and COMMIT
  CONTEXT=$1 OWNER=$2 COMMIT=${3-} # COMMIT is that of the input files from which this runbook comes
  WORK=${XDG_STATE_HOME:-$HOME/.local/state}/runbook/$1-$2
  (umask 077; mkdir -p -- "$WORK/values")
}

programs() { # NAME...: the programs that must be there
  runbook_programs=("$@")
}

value() { # NAME TEXT
  printf -v "$1" %s "$2"
}

secret() { # NAME COMMAND...: the command prints the secret
  printf -v "$1_FILE" %s "$PRIVATE/$1"
  runbook_secret[$1]=$(printf '%q ' "${@:2}")
}

optional() { # NAME COMMAND...: a part that not every value has. Without it, the file of the secret is there and empty.
  secret "$@"
  runbook_optional[$1]=yes
}

later() { # NAME VALUE [PART]: a secret that a page makes. VALUE is its name for `bootwright secret`.
  secret "$1" bootwright secret reveal --context "$CONTEXT" --name "$2" ${3:+--part "$3"}
  runbook_later[$1]="${3:--} $2"
}

machine() { # NAME local, or NAME USER@ADDRESS PORT KEY HOST_KEY. KEY is the name of a secret, HOST_KEY of a variable.
  runbook_machine[$1]="${*:2}"
}

proxy() { # HTTP HTTPS EXCEPTIONS [USERNAME PASSWORD]: how this host reaches other networks. The last two are names of secrets.
  runbook_proxy=("$@")
}

ready() { # reads the secrets, and says what is missing
  local name missing='' yet='' code=0
  for name in "${runbook_programs[@]}"; do
    command -v "$name" > /dev/null || { echo "The program $name is missing." >&2; code=1; }
  done
  for name in $(printf '%s\n' "${!runbook_secret[@]}" | sort); do
    runbook_fetch "$name" && continue
    if [ -n "${runbook_later[$name]-}" ]; then yet+=" $name"; continue; fi
    missing+=" $name"
    grep -q 'cli\.unknown' "$PRIVATE/error" || cat -- "$PRIVATE/error" >&2 # that one only says that there is no value
  done
  [ -z "$yet" ] || echo "Later pages make these secrets:$yet"
  [ -z "$missing" ] || { echo "These secrets have no value:$missing. Step 2 of README.md gives them one." >&2; code=1; }
  if [ "$code" -eq 0 ]; then echo ready; else echo 'NOT READY. Correct this, then paste the block again.' >&2; fi
  return "$code"
}

# --- For the blocks of the pages ------------------------------------------------------------------------------------

begin() { # NAME...: starts a block. It goes no further while one of these variables is empty. At the end it prints `ok`.
  if [ "$BASH_SUBSHELL" -eq 0 ]; then
    echo 'NOT OK. Paste the whole block, from its first bracket to its last one.' >&2
    return 1
  fi
  set -euo pipefail
  shopt -s inherit_errexit
  umask 077
  exec < /dev/null
  runbook_block=$BASHPID runbook_try=$BASHPID runbook_names=" $* " runbook_finally=()
  FILES=$(mktemp -d "$PRIVATE/block.XXXXXX")
  export TMPDIR=$FILES
  trap runbook_end EXIT
  trap 'exit 255' TERM
  trap 'exit 130' INT HUP
  local name empty=''
  for name; do
    runbook_load "$name" || empty+=" $name"
  done
  [ -z "$empty" ] || stop "These variables have no value:$empty. Paste the start block of README.md again. If a page" \
    "makes the variable, do that page first."
  runbook_egress "$@"
}

fill() { # FOLDER FILE...: copies the files of a page to $FILES. These ones get the value in the place of each ${NAME}, also of a secret.
  local folder=$1 file rest text name value line
  [ "$folder" = . ] || cp --recursive -- "$RUNBOOK/$folder/." "$FILES" || stop "Copy the whole folder of the runbook."
  for file in "${@:2}"; do
    [ -r "$RUNBOOK/$folder/$file" ] || stop "The file $folder/$file is missing. Copy the whole folder of the runbook."
    text='' rest=''
    IFS= read -r -d '' rest < "$RUNBOOK/$folder/$file" || true
    # shellcheck disable=SC2016 # this is text of the file
    while [[ $rest == *'${'* ]]; do
      text+=${rest%%'${'*} rest=${rest#*'${'} name=${rest%%\}*}
      if [[ $name == [!A-Z]* || $runbook_names != *" $name "* ]]; then
        text+='${'
        continue
      fi
      rest=${rest#*\}}
      if [ -n "${runbook_secret[$name]-}" ]; then value=$(<"$PRIVATE/$name"); else value=${!name}; fi
      # Between double quotes, some characters need a mark in JSON, in YAML and for curl.
      line=${text##*$'\n'} line=${line//\\[\\\"]/} line=${line//[^\"]/}
      if ((${#line} % 2)); then
        value=${value//\\/\\\\} value=${value//\"/\\\"} value=${value//$'\n'/\\n}
        value=${value//$'\t'/\\t} value=${value//$'\r'/\\r}
      fi
      text+=$value
    done
    mkdir -p -- "$(dirname -- "$FILES/$file")"
    printf %s "$text$rest" > "$FILES/$file"
  done
}

names() { # FILE: the variables in a file of this runbook, for `begin`
  grep -oE '\$\{[A-Z][A-Z0-9_]*\}' "$RUNBOOK/$1" | tr -dc 'A-Z0-9_\n' | sort -u
}

keep() { # NAME...: saves variables of this block for the next ones. A secret goes to the keyring, with its other parts.
  local name place part said words files
  local -A places=()
  for name; do
    if [ -n "${runbook_later[$name]-}" ]; then
      [ -s "$PRIVATE/$name" ] || stop "The secret $name is empty."
      places[${runbook_later[$name]#* }]=yes
    else
      [ -n "${!name-}" ] || stop "The variable $name is empty."
      { printf '%s\n' "${!name}" > "$WORK/values/$name.new" && mv -f -- "$WORK/values/$name.new" "$WORK/values/$name"; } ||
        stop "The variable $name could not be saved."
    fi
  done
  for place in "${!places[@]}"; do
    words=() files=()
    for name in "${!runbook_later[@]}"; do
      [[ ${runbook_later[$name]#* } == "$place" && -s $PRIVATE/$name ]] || continue
      part=${runbook_later[$name]%% *}
      [ "$part" = - ] || words+=(--part "$part")
      words+=(--from-file "$PRIVATE/$name") files+=("$PRIVATE/$name")
    done
    # What is not saved goes: the next try must not take it for the value of the keyring.
    said=$(bootwright secret set --context "$CONTEXT" --name "$place" "${words[@]}" --yes 2>&1) ||
      { rm -f -- "${files[@]}"; stop "The secret $place could not be saved. $said"; }
  done
}

once() { # NAME COMMAND...: makes a value and keeps it. Pasted again, it is the same value.
  local text code
  if runbook_load "$1"; then return; fi
  [ -z "${runbook_later[$1]-}" ] || grep -q 'cli\.unknown' "$PRIVATE/error" || stop "The keyring gave no answer: $(<"$PRIVATE/error")"
  set +e
  text=$(set -e; "${@:2}")
  code=$?
  set -e
  [ "$code" -eq 0 ] || stop "This gave no value for $1: ${*:2}"
  if [ -n "${runbook_later[$1]-}" ]; then printf %s "$text" > "$PRIVATE/$1"; else printf -v "$1" %s "$text"; fi
  keep "$1"
}

on() { # MACHINE COMMAND...: runs a command as root on a machine. The command gets the standard input of `on`.
  local machine=$1 login port key host_key config command code=0
  shift
  read -r login port key host_key <<< "${runbook_machine[$machine]-}"
  if [ "$login" = local ]; then
    if [ "$EUID" -eq 0 ]; then
      "$@"
    elif [ -s "$FILES/.proxy" ]; then
      # `sudo` drops the proxy from the environment, and everybody could read the login in an argument.
      # shellcheck disable=SC2016 # the other bash reads this
      sudo -- bash -c 'while IFS= read -r line; do export "$line"; done < "$0"; exec "$@"' "$FILES/.proxy" "$@"
    else
      sudo -- "$@"
    fi
    return
  fi
  [ -n "${host_key-}" ] || stop "README.md does not say how to reach the machine $machine."
  for command in "$key" "$host_key"; do
    runbook_load "$command" || stop "The variable $command has no value, so nobody can reach the machine $machine."
  done
  config=$FILES/.ssh-$machine
  printf '%s %s\n' "$machine" "${!host_key}" > "$config-known"
  printf '%s\n' 'Host *' "HostName ${login#*@}" "User ${login%%@*}" "Port $port" "IdentityFile $PRIVATE/$key" \
    "HostKeyAlias $machine" "UserKnownHostsFile $config-known" 'GlobalKnownHostsFile none' \
    'StrictHostKeyChecking yes' 'UpdateHostKeys no' 'CheckHostIP no' 'IdentitiesOnly yes' 'IdentityAgent none' \
    'PreferredAuthentications publickey' 'BatchMode yes' 'ClearAllForwardings yes' 'ForwardAgent no' \
    'ForwardX11 no' 'RequestTTY no' 'ControlPath none' 'ConnectTimeout 15' 'ServerAliveInterval 15' \
    'ServerAliveCountMax 3' 'Include /etc/crypto-policies/back-ends/openssh.config' > "$config"
  command=$(printf '%q ' /usr/bin/env LC_ALL=C.UTF-8 "$@")
  [ "${login%%@*}" = root ] || command="sudo -n -- $command"
  ssh -F "$config" "$machine" "$command" || code=$?
  [ "$code" -ne 255 ] || runbook_lost "$machine"
  return "$code"
}

retry() { # SECONDS COMMAND...: runs a command again until it succeeds. A lost connection only means "not yet".
  local limit=$1 end=$((SECONDS + $1)) said='' now code output=$FILES/.output-$BASHPID input=$FILES/.input-$BASHPID
  shift
  cat > "$input"
  while :; do
    set +e
    (
      set -e
      # shellcheck disable=SC2030 # only this shell needs it
      runbook_try=$BASHPID
      trap 'exit 255' TERM # of `runbook_lost`. Without this, bash prints `Terminated`, and that looks like an error.
      "$@"
    ) < "$input" > "$output" 2>&1
    code=$?
    set -e
    [ "$code" -ne 0 ] || break
    now=$(grep -v '^ *$' -- "$output" | tail -n 1) || now='it gives no reason'
    [ "$now" = "$said" ] || echo "  not yet: $now" >&2
    said=$now
    [ "$SECONDS" -lt "$end" ] || { cat -- "$output" >&2; stop "This did not succeed in $limit seconds: $*"; }
    sleep "${RUNBOOK_PAUSE:-5}"
  done
  cat -- "$output"
}

finally() { # COMMAND...: runs a command when the block ends, also when it fails
  runbook_finally=("$(printf '%q ' "$@")" "${runbook_finally[@]}")
}

stop() { # TEXT...: ends the block, wherever this is called, because it is not safe to go on
  echo "STOP. $*" >> "$FILES/.said"
  # shellcheck disable=SC2031 # it is the shell of the block, also inside of `retry`
  [ "$BASHPID" -eq "$runbook_block" ] || kill -TERM "$runbook_block"
  exit 1
}

label() { # MARK: an owner mark in the form of the label bootwright.io/owner
  local name hash
  name=$(sed -E 's/[^A-Za-z0-9._-]+/-/g' <<< "$1" | cut -c -46) && hash=$(printf %s "$1" | sha256sum | cut -c -16) &&
    printf '%s-%s\n' "$name" "$hash"
}

apply() { # KUBECONFIG MARK FILE [MANAGER [EXISTING...]]: brings the objects of a file to a cluster, each one with the mark
  # EXISTING is one that the cluster makes itself, for example 'Role view in demo'. It gets the fields, but no mark.
  local owner one name found objects existing
  owner=$(label "$2") || return 1
  objects=$(kubectl label --local --overwrite --filename "$3" --output json "bootwright.io/owner=$owner" |
    jq -s -c 'sort_by({"Namespace": 0, "CustomResourceDefinition": 1}[.kind] // 2)[]') || return 1
  existing=$(printf '%s\n' "${@:5}")
  while read -r one <&3; do
    name=$(runbook_name <<< "$one")
    ! grep -qxF -- "$name" <<< "$existing" || continue
    found=$(runbook_find "$1" <<< "$one") || stop "The cluster did not say whether this is there: $name"
    [ -z "$found" ] || runbook_prove "$owner" "$found"
  done 3<<< "$objects"
  while read -r one <&3; do
    name=$(runbook_name <<< "$one") found=$owner
    ! grep -qxF -- "$name" <<< "$existing" || found=''
    retry 600 runbook_put "$1" "$found" "${4:-bootwright}" <<< "$one"
    [[ $name != CustomResourceDefinition* ]] ||
      retry 600 kubectl --kubeconfig "$1" wait --for condition=Established --timeout 5s --filename - <<< "$one"
  done 3<<< "$objects"
}

applied() { # prints what `apply` made in this block, as JSON on one line
  : >> "$FILES/.applied"
  jq -s -c . "$FILES/.applied"
}

kube_namespace() { # KUBECONFIG MARK NAME...: prints for `apply` each Namespace that is missing or ours. One of others stays as it is.
  local name one found owner whose
  owner=$(label "$2")
  for name in "${@:3}"; do
    one=$(jq -n -c --arg name "$name" '{apiVersion: "v1", kind: "Namespace", metadata: {name: $name}}')
    found=$(runbook_find "$1" <<< "$one") || stop "The cluster did not say whether this is there: Namespace $name"
    if [ -n "$found" ]; then whose=$(runbook_owner "$found"); else whose=$owner; fi
    [ "$whose" != "$owner" ] || echo "$one"
  done
}

kube_secret() { # NAMESPACE NAME TYPE KEY=FILE...: prints a Secret for `apply`. A part whose file is empty is left out.
  local one from=()
  for one in "${@:4}"; do
    [ ! -s "${one#*=}" ] || from+=(--from-file "$one")
  done
  kubectl create secret generic "$2" --type "$3" "${from[@]}" --dry-run=client --output json |
    jq -c --arg namespace "$1" '{apiVersion, kind, type, metadata: {name: .metadata.name, namespace: $namespace}, data}'
}

absent() { # KUBECONFIG FILE: prints `yes` when the cluster has none of the objects of the file. Else it ends the block.
  local all one found
  all=$(jq -c . "$2")
  while read -r one <&3; do
    found=$(runbook_find "$1" <<< "$one") || stop "The cluster did not say whether this is there: $(runbook_name <<< "$one")"
    [ -z "$found" ] || stop "This is there already, so it belongs to somebody else: $(runbook_name <<< "$one")"
  done 3<<< "$all"
  echo yes
}

chart() { # KUBECONFIG FOLDER RELEASE [NAMESPACE]: renders the chart of a step for the version and the kinds of the cluster
  local step=${2##*/} version group kinds one args=()
  version=$(kubectl --kubeconfig "$1" get --raw /version | jq -r .gitVersion)
  kubectl --kubeconfig "$1" api-versions > "$FILES/.versions"
  while read -r group <&3; do
    if [[ $group == */* ]]; then one=/apis/$group; else one=/api/$group; fi
    kinds=$(kubectl --kubeconfig "$1" get --raw "$one" | jq -r '.resources[].kind' | sort -u)
    args+=(--api-versions "$group")
    for one in $kinds; do args+=(--api-versions "$group/$one"); done
  done 3< "$FILES/.versions"
  mkdir -p -- "$2/charts"
  ln -sfn -- "../../../../common/$step" "$2/charts/$step"
  helm template "$3" "$2" --include-crds ${4:+--namespace "$4"} --kube-version "$version" "${args[@]}"
}

content() { # FOLDER TO: writes a folder of the input files to TO, exactly as the commit of this runbook has it
  local entry mode id name
  git -C "$REPOSITORY" ls-tree -r -z "$COMMIT:$1" > "$FILES/.content"
  while IFS= read -r -d '' entry <&3; do # MODE blob ID<tab>NAME
    name=$2/${entry#*$'\t'} mode=${entry%% *} id=${entry%%$'\t'*} id=${id##* }
    mkdir -p -- "$(dirname -- "$name")"
    git -C "$REPOSITORY" cat-file blob "$id" > "$name"
    [ "$mode" != 100755 ] || chmod u+x -- "$name"
  done 3< "$FILES/.content"
}

remote() { # URL BRANCH CA_FILE READ_USER READ_FILE WRITE_USER WRITE_FILE: the Git repository for `push`. CA_FILE can be empty.
  runbook_remote=("$@")
}

push() { # FOLDER MESSAGE_FILE [KNOWN]: brings the files of a folder to the branch, and prints the commit that it has then
  # Without KNOWN, the branch must not be there yet, or hold exactly these files. KNOWN is a commit that an earlier page
  # pushed: then the branch gets the files that it lacks. No file of the branch ever changes.
  local url=${runbook_remote[0]} branch=refs/heads/${runbook_remote[1]} folder=$1 known=${3-} host tree there head commit=''
  {
    runbook_git - init --quiet --bare --template=
    mkdir -p -- "$FILES/.git/info"
    echo '* -text -filter -ident -working-tree-encoding' > "$FILES/.git/info/attributes" # Git changes no byte
    runbook_git - -C "$folder" --work-tree . add --all --force .
    tree=$(runbook_git - write-tree)
    head=$(runbook_git read ls-remote "$url" "$branch") head=${head%%$'\t'*}
    if [ -n "$head" ]; then
      runbook_git read fetch --quiet --no-tags --no-write-fetch-head "$url" "+$branch:refs/seen"
      if [ -n "$known" ] && runbook_git - merge-base --is-ancestor "$known" "$head"; then
        runbook_git - ls-tree -r -z "$head" > "$FILES/.tree"
        runbook_git - update-index -z --index-info < "$FILES/.tree"
        tree=$(runbook_git - write-tree)
      else
        known=''
      fi
      there=$(runbook_git - rev-parse "$head^{tree}")
      [ "$tree" != "$there" ] || commit=$head
      [ -n "$commit$known" ] || stop "The branch ${runbook_remote[1]} of $url has content that no page of this runbook pushed." \
        "Name an empty project or another branch in the input."
    fi
    if [ -z "$commit" ]; then
      host=${url#*://} host=${host%%[:/]*}
      GIT_AUTHOR_DATE=$(git -C "$REPOSITORY" show --no-patch --format=%cI "$COMMIT")
      export GIT_AUTHOR_DATE GIT_COMMITTER_DATE=$GIT_AUTHOR_DATE GIT_AUTHOR_NAME=Bootwright GIT_COMMITTER_NAME=Bootwright
      export GIT_AUTHOR_EMAIL=bootwright@$host GIT_COMMITTER_EMAIL=bootwright@$host
      commit=$(runbook_git - commit-tree "$tree" ${head:+-p "$head"} -F "$2")
      runbook_git write push --quiet "$url" "$commit:$branch"
      head=$(runbook_git read ls-remote "$url" "$branch")
      [ "${head%%$'\t'*}" = "$commit" ] || stop "The login that only reads does not see the pushed commit in $url."
    fi
  } >&2
  printf '%s\n' "$commit"
}

unstarted() { # NAME...: ends the block when a page set one of these variables before. An installer then runs, or has ended.
  local name old=''
  for name; do
    ! runbook_load "$name" || old+=" $(printf %q "$WORK/values/$name")"
  done
  [ -z "$old" ] || stop "The installer was started before, and it must not start again. Go on at the block where you stopped." \
    "Only when it failed: turn the machine off, paste the next line, and then this block again."$'\n'"  rm --$old"
}

publish() { # MACHINE SERVER PATH FROM FILE...: gives files of the folder FROM on an artifact server below PATH, all at once
  on "$1" bash -s -- "${@:2}" << 'EOF'
set -euo pipefail
server=$1 path=$2 from=$3 new=$1/building/$2
rm -rf -- "$new" "$server/served/$path"
for file in "${@:4}"; do
  mkdir -p -- "$(dirname -- "$new/$file")"
  cp --reflink=auto -- "$from/$file" "$new/$file"
done
chown --recursive 0:0 -- "$new"
find "$new" -type d -exec chmod 0711 -- {} +
find "$new" -type f -exec chmod 0640 -- {} +
[ ! -e /sys/fs/selinux/enforce ] || chcon --recursive --reference="$server/served" -- "$new"
mv --no-target-directory -- "$new" "$server/served/$path"
EOF
}

withdraw() { # MACHINE SERVER NAME: takes what `publish` gave below the path in the variable NAME away, if there is one
  runbook_load "$3" || return 0
  on "$1" bash -s -- "$2" "${!3}" << 'EOF'
set -euo pipefail
rm -rf -- "$1/served/$2" "$1/building/$2"
left=$(find "$1" -mindepth 2 -maxdepth 2 '(' -path "$1/served/*" -o -path "$1/building/*" ')' -print -quit)
# The log holds the paths and what the installers told. The server writes in its folder, so a link there is not followed.
[ -n "$left" ] || [ -L "$1/log/access.log" ] || truncate --no-create --size=0 -- "$1/log/access.log"
EOF
}

# --- Only for the functions above -----------------------------------------------------------------------------------

runbook_load() { # NAME: finds the value of a variable or a secret. It fails when there is none.
  local secret=$1
  [ -n "${runbook_secret[$1]-}" ] || secret=${1%_FILE}
  if [ -n "${runbook_secret[$secret]-}" ]; then
    [ -s "$PRIVATE/$secret" ] || runbook_fetch "$secret"
  else
    [ ! -e "$WORK/values/$1" ] || printf -v "$1" %s "$(<"$WORK/values/$1")"
    [ -n "${!1-}" ]
  fi
}

runbook_fetch() { # NAME: writes a secret to its private file. That of an optional one can be empty.
  local file=$PRIVATE/$1 optional=${runbook_optional[$1]-}
  if ! (umask 077; eval "${runbook_secret[$1]}" > "$file.new") 2> "$PRIVATE/error"; then
    [[ -n $optional && $(<"$PRIVATE/error") == *cli.unknown* ]] || return 1
    : > "$file.new"
  fi
  [[ -n $optional || -s $file.new ]] && mv -f -- "$file.new" "$file"
}

runbook_egress() { # NAME...: gives the proxy of this host, and no other one, to the programs of the block
  local name login='' http=${runbook_proxy[0]-} https=${runbook_proxy[1]-} direct=${runbook_proxy[2]-}
  unset http_proxy https_proxy no_proxy all_proxy HTTP_PROXY HTTPS_PROXY NO_PROXY ALL_PROXY
  [ -n "$http$https" ] || return 0
  for name in "${runbook_proxy[@]:3}"; do
    runbook_load "$name" || stop "The variable $name has no value, and the proxy asks for it."
    login+=${login:+:}$(printf %s "$(<"$PRIVATE/$name")" | od -An -v -tx1 | tr -d '\n' | tr ' ' %)
  done
  if [ -n "$login" ]; then
    http=${http:+${http%%://*}://$login@${http#*://}} https=${https:+${https%%://*}://$login@${https#*://}}
  fi
  for name; do # the host that a kubeconfig names is reached directly
    [[ $name != *_FILE || -z ${runbook_secret[${name%_FILE}]-} ]] || direct+=$(sed -nE 's#.*"?server"?: *"?https?://(\[[^]]+\]|[^]":/ ]+).*#,\1#p' "${!name}" | tr -d '\n[]')
  done
  {
    [ -z "$http" ] || printf '%s\n' "http_proxy=$http" "HTTP_PROXY=$http"
    [ -z "$https" ] || printf '%s\n' "https_proxy=$https" "HTTPS_PROXY=$https"
    [ -z "$direct" ] || printf '%s\n' "no_proxy=${direct#,}" "NO_PROXY=${direct#,}"
  } > "$FILES/.proxy"
  while IFS= read -r name; do export "${name?}"; done < "$FILES/.proxy"
}

runbook_name() { # the kind and the name of the object of standard input
  jq -r '"\(.kind) \(.metadata.name)" + if .metadata.namespace then " in \(.metadata.namespace)" else "" end'
}

runbook_find() { # KUBECONFIG: the object of standard input as the cluster has it. It prints nothing when there is none.
  local one=$FILES/.one-$BASHPID
  cat > "$one"
  if kubectl --kubeconfig "$1" get --ignore-not-found --output json --filename "$one" > "$one.found" 2> "$one.error"; then
    jq -c '(.items // [.])[0]' "$one.found"
  else
    grep -q 'no matches for kind' "$one.error" || { cat -- "$one.error" >&2; return 1; }
  fi
}

runbook_owner() { # OBJECT: the label of its owner
  jq -r '.metadata.labels["bootwright.io/owner"] // "nobody"' <<< "$1"
}

runbook_prove() { # OWNER OBJECT: ends the block when an object of the cluster belongs to somebody else
  [ "$(runbook_owner "$2")" = "$1" ] ||
    stop "This is there already and belongs to somebody else: $(runbook_name <<< "$2")"
}

runbook_put() { # KUBECONFIG OWNER MANAGER: one try to apply the object of standard input. Without OWNER, the cluster makes it.
  local one found said code=0 change='.metadata.resourceVersion = "1"' # no object ever has it, so this only makes a new one
  one=$(cat)
  found=$(runbook_find "$1" <<< "$one")
  if [ -n "$found" ]; then
    [ -z "$2" ] || runbook_prove "$2" "$found"
    [ "$(jq '.metadata.deletionTimestamp' <<< "$found")" = null ] || { echo 'the old one is on its way out'; return 1; }
    change=".metadata.uid = $(jq '.metadata.uid' <<< "$found")" # the cluster changes only the object that was read here
  fi
  if [ -z "$2" ]; then
    [ -n "$found" ] || { echo 'the cluster has not made it yet'; return 1; }
    change+=' | del(.metadata.labels["bootwright.io/owner"]) | if .metadata.labels == {} then del(.metadata.labels) else . end'
  fi
  said=$(jq -c "$change" <<< "$one" | kubectl --kubeconfig "$1" apply --server-side --force-conflicts --validate=strict \
    --field-manager "$3" --output json --filename - 2>&1 > "$FILES/.now") || code=$?
  [ -z "$said" ] || echo "$said"
  if [ "$code" -eq 0 ]; then
    echo "applied: $(runbook_name < "$FILES/.now")"
    jq -c '{apiVersion, kind, namespace: .metadata.namespace, name: .metadata.name, uid: .metadata.uid}
      | with_entries(select(.value))' "$FILES/.now" >> "$FILES/.applied"
  fi
  # The server is busy, or somebody changed the object in between: look again. Any other refusal stays.
  [ "$code" -eq 0 ] || ! grep -Eq '^Error from server \(|^The .+ is invalid|failed to create typed|x509:|must be logged in' <<< "$said" ||
    grep -Eq '\((InternalError|ServiceUnavailable|Timeout|ServerTimeout|TooManyRequests|Conflict)\)|metadata\.uid: Invalid|could not find' <<< "$said" ||
    stop "The cluster refuses this: $said"
  return "$code"
}

runbook_git() { # read|write|- ARGUMENT...: runs Git with this login and without the settings of this account
  local user='' file='' trust=${runbook_remote[2]}
  [ "$1" != read ] || user=${runbook_remote[3]} file=${runbook_remote[4]}
  [ "$1" != write ] || user=${runbook_remote[5]} file=${runbook_remote[6]}
  # The password goes from its file to Git by a pipe.
  # shellcheck disable=SC2016 # the shell that Git starts reads this
  LOGIN_USER=$user LOGIN_FILE=$file GIT_DIR=$FILES/.git GIT_INDEX_FILE=$FILES/.index GIT_CONFIG_NOSYSTEM=1 \
    GIT_CONFIG_GLOBAL=/dev/null GIT_TERMINAL_PROMPT=0 GIT_ASKPASS=/bin/false GIT_ALLOW_PROTOCOL=https \
    git -c core.hooksPath=/dev/null -c gc.auto=0 -c credential.helper= \
    -c 'credential.helper=!f() { [ "$1" != get ] || printf "username=%s\npassword=%s\n" "$LOGIN_USER" "$(cat "$LOGIN_FILE")"; }; f' \
    -c http.followRedirects=false -c http.sslVerify=true -c http.lowSpeedLimit=1 -c http.lowSpeedTime=120 \
    ${trust:+-c "http.sslCAInfo=$trust"} "${@:2}"
}

runbook_lost() { # MACHINE: no question has an answer now. So this ends the block, or one try of `retry`.
  local said="The connection to $1 failed. Nobody knows how far the last command came."
  # shellcheck disable=SC2031 # `retry` changes it in its own shell
  [ "$runbook_try" -ne "$runbook_block" ] || stop "$said"
  echo "$said" >&2
  # shellcheck disable=SC2031
  [ "$BASHPID" -eq "$runbook_try" ] || kill -TERM "$runbook_try"
  exit 255
}

runbook_end() {
  local code=$? command=$BASH_COMMAND one
  trap - EXIT
  trap '' TERM INT HUP
  set +e
  [ "$code" -eq 0 ] || cat -- "$FILES/.said" >&2 2> /dev/null || echo "This command ended with $code: $command" >&2
  for one in "${runbook_finally[@]}"; do
    (eval "$one") || { code=1; echo "This did not work: $one" >&2; }
  done
  rm -rf -- "$FILES"
  if [ "$code" -eq 0 ]; then
    printf '\nok\n'
  else
    printf '\nNOT OK. Read the messages above. When the cause is gone, paste the same block again.\n' >&2
  fi
  exit "$code"
}
