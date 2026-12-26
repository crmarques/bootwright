"""The runbook: what a person types to get the same group, projects and logins."""

import json
import urllib.parse

from bootwright.call import Failure

from lib import contents

# The functions of all blocks. `token` is the file with the token of the block. A function that `once` calls does not
# end at a failure by itself, so each step here says `stop`.
FUNCTIONS = r"""ask() { # STATUSES METHOD PATH [OPTION...]: asks GitLab. $answer gets the status, $FILES/answer the text.
  local status said
  printf 'Authorization: Bearer %s\n' "$(<"$token")" > "$FILES/header"
  : > "$FILES/answer"
  status=$(curl --config "$FILES/curl" --header "@$FILES/header" --request "$2" "${@:4}" \
    --output "$FILES/answer" --write-out '%{http_code}' "$api/$3") || stop "GitLab gave no answer to $2 $3."
  if [[ " $1 " != *" $status "* ]]; then
    said=$(jq -c '{message, error}' "$FILES/answer") || said='It gives no reason.'
    stop "GitLab answers $2 $3 with the status $status. $said"
  fi
  answer=$status
}

answers() { # whether GitLab is there. This needs no token.
  answer=$(curl --config "$FILES/curl" --output "$FILES/answer" --write-out '%{http_code}' "$api/version")
  [[ $answer == 200 || $answer == 401 ]] || { echo "GitLab answers with the status $answer"; return 1; }
}

ours() { # PATH: goes on only when the group or project of the answer has this path and our mark
  local found
  found=$(jq --arg path "$1" --arg mark "$mark" '(.path_with_namespace // .full_path) == $path
    and any(.description // "" | split(" ")[]; . == $mark)' "$FILES/answer")
  [ "$found" = true ] || stop "This is there already and belongs to somebody else: $1"
}

scopes() { # goes on only when the token can make projects and push
  ask '200 401' GET personal_access_tokens/self
  [ "$answer" = 200 ] || stop 'GitLab refuses the token of Bootwright. Store a good one first.'
  local found
  found=$(jq '.scopes | contains(["api", "write_repository"])' "$FILES/answer")
  [ "$found" = true ] || stop 'The token of Bootwright needs the scopes api and write_repository.'
}

revoke() { # FOLDER QUERY NAME ID: ends each token of this name, but not the one with this id
  local ids id
  ask 200 GET "$1?${2}per_page=100"
  ids=$(jq -r --arg name "$3" --argjson id "$4" 'if length == 100 then error("too many tokens") else .[] end
    | select(.name == $name and .id != $id and (.revoked | not)) | .id' "$FILES/answer") ||
    stop "Nobody knows which tokens with the name $3 are left."
  for id in $ids; do ask '204 404' DELETE "$1/$id"; done
}

protection() { # PROJECT BRANCH: prints `good`, `none`, `weak`, or another rule that lets more people push
  ask 200 GET "$1/protected_branches?per_page=100"
  jq -r --arg branch "$2" 'def strict: (.allow_force_push | not)
      and all(.push_access_levels, .merge_access_levels; length == 1 and .[0].access_level == 40
        and (.[0] | .user_id // .group_id // .deploy_key_id) == null);
    (map(select((.name | contains("*")) and (strict | not)))[0].name) as $wide
    | map(select(.name == $branch))[0]
    | if $wide then "The rule \($wide)" elif . == null then "none" elif strict then "good" else "weak" end' \
    "$FILES/answer"
}

reads() { # ADDRESS FILE: whether Git reads the repository with the token of this file
  { cat "$FILES/curl"; printf 'user = "git:%s"\n' "$(<"$2")"; } > "$FILES/reader"
  answer=$(curl --config "$FILES/reader" --output "$FILES/answer" --write-out '%{http_code}' \
    "$1/info/refs?service=git-upload-pack") || stop 'GitLab gave no answer to Git.'
  case $answer in
    200) ;;
    401 | 403 | 404) return 1 ;;
    *) stop "GitLab answers Git with the status $answer." ;;
  esac
}
"""

START = """\
. "$FILES/gitlab.sh"
api="%(url)s/api/v4" mark="%(mark)s"
token="%(token)s"
"""

TOKEN = """\
retry 900 answers

end_first() {
  ask '204 401' DELETE personal_access_tokens/self
  ask 401 GET personal_access_tokens/self
}

cluster() {
  kubectl --kubeconfig "%(kubeconfig)s" --namespace "%(namespace)s" "$@"
}

make() {
  # The Toolbox is the administration pod of GitLab. The script makes a token of `root` with our value.
  cluster get pods --selector app=toolbox --output json > "$FILES/pods" || stop 'The cluster names no pods.'
  pod=$(jq -r '[.items[] | select(.metadata.deletionTimestamp == null
    and any(.status.containerStatuses[]?; .name == "toolbox" and .ready)) | .metadata.name][0] // ""' \\
    "$FILES/pods")
  [ -n "$pod" ] || stop 'No Toolbox pod of GitLab is ready.'
  jq --rawfile value "$token" '.value = $value' "$FILES/first.json" > "$FILES/input" || stop 'No input.'
  script=$(cat "$FILES/token.rb")
  cluster exec -i "$pod" --container toolbox -- gitlab-rails runner "$script" < "$FILES/input" >&2 ||
    stop 'The script in the Toolbox failed.'
  ask 200 GET personal_access_tokens/self
  read -r id root < <(jq -r '"\\(.id) \\(.user_id)"' "$FILES/answer")
  name=$(jq -r .name "$FILES/first.json")
  revoke personal_access_tokens "user_id=$root&state=active&" "$name" "$id"

  ask 200 GET 'users?username=bootwright'
  user=$(jq --arg mark "$mark" '.[0] // empty
    | if (.is_admin | not) and any(.note // "" | split(" ")[]; . == $mark) then .id else "foreign" end' \\
    "$FILES/answer")
  if [ -z "$user" ]; then
    ask 201 POST users --data "@$FILES/user.json"
    user=$(jq .id "$FILES/answer")
  fi
  [[ $user =~ ^[0-9]+$ ]] || stop 'The user bootwright is there already and belongs to somebody else.'

  # GitLab shows a token only once. So one of an earlier try goes.
  revoke personal_access_tokens "user_id=$user&state=active&" bootwright 0
  end=$(date --utc --date '365 days' +%%F)
  jq --arg last "$end" '.expires_at = $last' "$FILES/lasting.json" > "$FILES/new.json" || stop 'No input.'
  ask 201 POST "users/$user/personal_access_tokens" --data "@$FILES/new.json"
  jq -j .token "$FILES/answer"
}

[ ! -s "$token" ] || end_first
openssl rand -hex 10 | tr -d '\\n' > "$token"
keep %(prefix)s_FIRST
finally end_first
once %(prefix)s_TOKEN make
lasting="${%(prefix)s_TOKEN_FILE}"
token=$lasting ask '200 401' GET personal_access_tokens/self
if [ "$answer" = 401 ]; then
  # It is of an earlier server, or somebody ended it. One that you stored yourself stays: `keep` says so.
  make > "$lasting"
  keep %(prefix)s_TOKEN
fi
"""

GROUP = """\
scopes
group="%(group)s"
ask '200 404' GET "groups/$group?with_projects=false"
[ "$answer" = 200 ] || ask 201 POST groups --data "@$FILES/group.json"
ours "$group"
read -r id visibility < <(jq -r '"\\(.id) \\(.visibility)"' "$FILES/answer")
[ "$visibility" = private ] || ask 200 PUT "groups/$id" --data '{"visibility": "private"}'
"""

PROJECT = """\
path="%(project)s"
name=$(jq --null-input -r --arg path "$path" '$path | @uri')
ask 200 GET "groups/%(group)s?with_projects=false"
group=$(jq .id "$FILES/answer")
ask '200 404' GET "projects/$name"
if [ "$answer" = 404 ]; then
  jq --argjson group "$group" --arg name "${path#*/}" \\
    '. + {name: $name, path: $name, namespace_id: $group}' "$FILES/project.json" > "$FILES/new.json"
  ask 201 POST projects --data "@$FILES/new.json"
fi
ours "$path"
read -r id visibility < <(jq -r '"\\(.id) \\(.visibility)"' "$FILES/answer")
[ "$visibility" = private ] || ask 200 PUT "projects/$id" --data '{"visibility": "private"}'
%(prefix)s_ID=$id
"""

BRANCH = """\
project="projects/${%(prefix)s_ID}" branch="%(branch)s"
found=$(protection "$project" "$branch")
case $found in
  good | none) ;;
  weak)
    name=$(jq --null-input -r --arg branch "$branch" '$branch | @uri')
    ask '204 404' DELETE "$project/protected_branches/$name"
    ;;
  *) stop "$found lets more people push. Remove it in GitLab, then paste this block again." ;;
esac
[ "$found" = good ] || ask 201 POST "$project/protected_branches" --data "@$FILES/rule.json"
"""

LOGIN = """\
folder="projects/${%(prefix)s_ID}/deploy_tokens"
make() {
  # GitLab shows a token only once. So one of an earlier try goes.
  revoke "$folder" '' bootwright-read 0
  ask 201 POST "$folder" --data "@$FILES/login.json"
  jq -j .token "$FILES/answer"
}
login="${%(prefix)s_READ_TOKEN_FILE}" address="%(address)s"
once %(prefix)s_READ_TOKEN make
if ! reads "$address" "$login"; then
  # It is of an earlier project, or somebody ended it.
  make > "$login"
  keep %(prefix)s_READ_TOKEN
  reads "$address" "$login"
fi
"""

CHECK_SERVER = """\
scopes
ask 200 GET "groups/%(group)s?with_projects=false"
ours "%(group)s"
visibility=$(jq -r .visibility "$FILES/answer")
[ "$visibility" = private ] || stop 'The group is not private.'
"""

CHECK_PROJECT = """\
path="%(project)s" address="%(address)s"
name=$(jq --null-input -r --arg path "$path" '$path | @uri')
ask 200 GET "projects/$name"
ours "$path"
visibility=$(jq -r .visibility "$FILES/answer")
[ "$visibility" = private ] || stop 'The project is not private.'
found=$(protection "projects/$name" "%(branch)s")
[ "$found" = good ] || stop 'The branch is not protected.'
reads "$address" "%(reader)s" || stop 'The engines cannot read the project.'
"""


def runbook(call):
    of_the_server = call.object["kind"] == "GitServer"
    server = call.spec if of_the_server else call.objects["GitServer/" + call.spec["serverRef"]]["spec"]
    words = dict(prefix=call.inputs["prefix"], mark=call.mark, url=server["url"], group=server["namespace"])
    curl = 'silent\nshow-error\nconnect-timeout = 15\nmax-time = 120\nheader = "Content-Type: application/json"\n'
    if server.get("trustBundleRef"):
        curl += 'cacert = "%s"\n' % call.secret_file(server["trustBundleRef"])

    def block(title, about, run, files=None, **more):
        texts = {name: one if isinstance(one, str) else json.dumps(one, indent=2)
                 for name, one in (files or {}).items()}
        return dict(more, title=title, about=about, run=(START + run) % words,
                    files={"gitlab.sh": FUNCTIONS, "curl": curl, **texts})

    return (_server if of_the_server else _repository)(call, words, block)


def _server(call, words, block):
    if call.inputs["operation"] == "read":
        words["token"] = call.record.get("writeCredentials") or call.secret_file(call.spec["managementTokenRef"])
        return {"instructions": [block(
            "Check the group and the token", "The token of Bootwright works, and the group is private.", CHECK_SERVER)]}
    if not call.inputs.get("cluster") or not call.inputs.get("namespace"):
        raise Failure("runbook.unsupported",
                      "The cluster of this server is not in the input, so nobody reaches its Toolbox.")
    prefix, lasting = words["prefix"], "${%s_TOKEN_FILE}" % words["prefix"]
    words.update(token="${%s_FIRST_FILE}" % prefix, namespace=call.inputs["namespace"],
                 kubeconfig=call.inputs["cluster"]["kubeconfig"])
    first = block(
        "Make the user of Bootwright and its token",
        "Only a token of `root` can make a user, so the Toolbox makes one for the time of this block. When you stored a "
        "token of your own, this block keeps it and makes no user.",
        TOKEN, {"token.rb": contents.SCRIPT, "first.json": contents.first_token(call.mark),
                "user.json": contents.user(call.mark, "${%s_HOST}" % prefix),
                "lasting.json": {"name": contents.USER, "scopes": contents.SCOPES}},
        makes=[prefix + "_FIRST", prefix + "_TOKEN"])
    words["token"] = lasting
    return {
        "programs": ["curl", "jq", "kubectl", "openssl"],
        "variables": [{"name": prefix + "_HOST", "value": urllib.parse.urlsplit(call.real.spec["url"]).hostname,
                       "about": "the name of the server in its address"}],
        "outputs": {"temporaryCredentials": "${%s_FIRST_FILE}" % prefix, "writeCredentials": lasting},
        "instructions": [first, block("Make the group", "It is private and holds all projects of the platform.", GROUP,
                                      {"group.json": contents.group(call.mark, call.spec["namespace"])})]}


def _repository(call, words, block):
    prefix = words["prefix"]
    words.update(project=call.spec["project"], branch=call.spec["branch"], reader=call.record.get("readCredentials"),
                 address="%s/%s.git" % (words["url"], call.spec["project"]),
                 token=call.secret_file(call.objects["GitServer/" + call.spec["serverRef"]]["spec"]["managementTokenRef"]))
    if call.inputs["operation"] == "read":
        return {"instructions": [block(
            "Check the project", "It is private, its branch is protected, and the engines can read it.", CHECK_PROJECT)]}
    whole = contents.project(call.mark, "", 0)
    empty = {name: whole[name] for name in ("visibility", "description")}
    return {
        "programs": ["curl", "jq"],
        "outputs": {"url": words["address"], "readCredentials": "${%s_READ_TOKEN_FILE}" % prefix},
        "instructions": [
            block("Make the project", "It is private and empty. The first push makes its branch.", PROJECT,
                  {"project.json": empty}, makes=[prefix + "_ID"]),
            block("Protect the branch", "Only maintainers can push and merge, and nobody can rewrite it.", BRANCH,
                  {"rule.json": contents.rule(call.spec["branch"])}),
            block("Make the login of the engines", "It can read this one project and nothing else. It has no end, because an "
                  "engine without a login gets no change any more.", LOGIN, {"login.json": contents.read_login()},
                  makes=[prefix + "_READ_TOKEN"])]}
