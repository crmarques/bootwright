#!/usr/bin/env bash
#
# Render one lab case into an input directory for this host.
#
#     labs/render.sh lab-rhel
#     labs/render.sh lab-rhel --set security.fips=true --out-dir ~/lab-renders/lab-rhel-fips
#     labs/render.sh lab-3-nodes-ceph --values ~/lab-renders/my-ceph.yaml
#
# A case is a directory beside this script holding values.yaml (its default
# input) and templates/ (one object per file, laid out as the input
# directory). What several cases repeat lives once in _base/<kit>/, laid out
# like templates/; the case's kits.txt names the kits it takes, one per line,
# and a kit file never shares a path with the case's own template. Each
# --values file and --set overrides values.yaml in order.
# host.address "auto" takes the source address of this host's default route.
# The output defaults to ~/lab-renders/<case>; a render replaces only an
# empty directory or an earlier render, never anything inside the repository.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cases=()
for dir in "$here"/*/; do
  [[ -f "$dir/values.yaml" && -d "$dir/templates" ]] && cases+=("$(basename "$dir")")
done

usage() {
  cat <<EOF
usage: labs/render.sh CASE [--values FILE]... [--set KEY=VALUE]... [--out-dir DIR]

cases: ${cases[*]}
EOF
}

(($#)) || { usage >&2; exit 1; }
case_name="$1"
shift
[[ "$case_name" == -h || "$case_name" == --help ]] && { usage; exit 0; }
case " ${cases[*]} " in
  *" $case_name "*) ;;
  *) echo "render.sh: unknown case: $case_name" >&2; usage >&2; exit 1 ;;
esac

overrides=()
out_dir="$HOME/lab-renders/$case_name"
while (($#)); do
  case "$1" in
    --values | --set)
      [[ $# -ge 2 && -n "$2" ]] || { echo "render.sh: $1 requires a value" >&2; exit 1; }
      if [[ "$1" == --values && ! -f "$2" ]]; then
        echo "render.sh: values file not found: $2" >&2
        exit 1
      fi
      overrides+=("$1" "$2")
      shift 2
      ;;
    --out-dir)
      [[ $# -ge 2 && -n "$2" ]] || { echo "render.sh: --out-dir requires a value" >&2; exit 1; }
      out_dir="$2"
      shift 2
      ;;
    -h | --help) usage; exit 0 ;;
    *) echo "render.sh: unexpected argument: $1" >&2; usage >&2; exit 1 ;;
  esac
done

command -v helm >/dev/null || { echo "render.sh: helm is required" >&2; exit 1; }

if [[ -L "$out_dir" ]]; then
  echo "render.sh: $out_dir is not a directory: it is a link" >&2
  exit 1
fi
abs_out="$(realpath -m -- "$out_dir")"
marker=".lab-render"
repo="$(realpath -m -- "$here/..")"
case "$abs_out" in
  "$repo" | "$repo"/*)
    echo "render.sh: refusing to render inside the repository: $abs_out" >&2
    exit 1
    ;;
esac
if [[ -e "$abs_out" ]]; then
  if [[ ! -d "$abs_out" || -L "$abs_out" ]]; then
    echo "render.sh: $abs_out is not a directory" >&2
    exit 1
  fi
  if [[ ! -f "$abs_out/$marker" && -n "$(ls -A -- "$abs_out")" ]]; then
    echo "render.sh: refusing to replace $abs_out: not empty and not an earlier render" >&2
    exit 1
  fi
fi

work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
mkdir -- "$work/chart"
cp -R -- "$here/$case_name/templates" "$here/$case_name/values.yaml" "$work/chart/"
printf 'apiVersion: v2\nname: %s\nversion: 0.1.0\n' "$case_name" >"$work/chart/Chart.yaml"

if [[ -f "$here/$case_name/kits.txt" ]]; then
  while IFS= read -r kit || [[ -n "$kit" ]]; do
    [[ -n "$kit" ]] || continue
    [[ -d "$here/_base/$kit" ]] || { echo "render.sh: $case_name names an unknown kit: $kit" >&2; exit 1; }
    while IFS= read -r -d '' file; do
      relative="${file#"$here/_base/$kit"/}"
      if [[ -e "$work/chart/templates/$relative" ]]; then
        echo "render.sh: $case_name and kit $kit both hold templates/$relative" >&2
        exit 1
      fi
      mkdir -p -- "$work/chart/templates/$(dirname -- "$relative")"
      cp -- "$file" "$work/chart/templates/$relative"
    done < <(find "$here/_base/$kit" -type f -print0)
  done <"$here/$case_name/kits.txt"
fi

# A failed probe leaves the address empty; only a case that asks for "auto"
# then stops, and its message names the missing default route.
detected=""
if route="$(ip -4 route get 192.0.2.1 2>&1)"; then
  detected="$(sed -n 's/.* src \([0-9.]*\).*/\1/p' <<<"$route")"
else
  echo "render.sh: the default-route probe failed: ip -4 route get 192.0.2.1: ${route:-no output}" >&2
fi
helm template "$case_name" "$work/chart" "${overrides[@]}" \
  --set "host.detectedAddress=$detected" --output-dir "$work/out" >/dev/null

# Helm writes each non-empty template under <case>/templates/ with a "# Source:"
# header; keep the documents, one blank line at most between lines. The render
# is assembled in the work directory and replaces the output only once whole.
rendered="$work/out/$case_name/templates"
staged="$work/input"
[[ -d "$rendered" ]] || { echo "render.sh: the case rendered no object" >&2; exit 1; }
while IFS= read -r -d '' file; do
  relative="${file#"$rendered"/}"
  mkdir -p -- "$staged/$(dirname -- "$relative")"
  awk '
    /^# Source:/ { next }
    /^---$/ && !started { next }
    /^[[:space:]]*$/ { blank = started; next }
    {
      if (blank) print ""
      print
      started = 1
      blank = 0
    }
  ' "$file" >"$staged/$relative"
done < <(find "$rendered" -type f -name '*.yaml' -print0)

if grep -rn '{{' "$staged" >/dev/null; then
  echo "render.sh: template syntax survived the render of $case_name" >&2
  exit 1
fi
: >"$staged/$marker"

rm -rf -- "$abs_out"
mkdir -p -- "$(dirname -- "$abs_out")"
cp -R -- "$staged" "$abs_out"

echo "render.sh: $case_name rendered to $abs_out"
