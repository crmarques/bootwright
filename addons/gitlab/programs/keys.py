"""The keys with which GitLab encrypts logins and tokens in its database, as the file `secrets.yml` that it reads.

All of them come from one token of the input. So they are the same again when everything is lost and built again. Only the key that
signs answers for other sites is a new one each time: nothing that is stored needs it. Keys that a cluster has already count more
than the token. The program of the step uses this file, and a person who follows the runbook runs the same file. So it needs only
the standard library. Of each cluster it gets the Secret with the keys, or an empty file, and first of all that of the primary:

    python3 -I keys.py TOKEN_FILE SIGNING_KEY_FILE [CLUSTER SECRET_FILE]...
"""

import base64
import hashlib
import hmac
import json
import re
import sys

SHORTEST = 32  # characters of the token
FILE = "secrets.yml"
HEX = ("secret_key_base", "otp_key_base", "db_key_base", "encrypted_settings_key_base")
SIGNING = "openid_connect_signing_key"
LISTS = ("active_record_encryption_primary_key", "active_record_encryption_deterministic_key")
SALT = "active_record_encryption_key_derivation_salt"


def wanted(secrets, token, signing):
    """The file for every cluster. `secrets` has the Secret of each one, or None. What this file lacks, `apply` would write over, and
    with it goes all that this key encrypted. So then it raises a ValueError. That names fields and never a value."""
    first, kept, known = None, None, {}
    for cluster, secret in secrets.items():
        if not secret:
            continue
        try:
            text = base64.b64decode((secret.get("data") or {}).get(FILE) or "", validate=True).decode("utf-8")
        except ValueError:
            text = ""
        has = fields(text)
        lacks = [name for name in (*HEX, SIGNING, *LISTS, SALT) if name not in has]
        if lacks:
            raise ValueError("Secret/gitlab-rails-secret of `%s` lacks %s. Save it, and find out who changed it. Delete it only when GitLab "
                             "never ran with it." % (cluster, quoted(lacks)))
        if first is None:
            first, kept, known = cluster, text, has
        other = [name for name in has if has[name] != known.get(name)]
        if other:
            raise ValueError("Secret/gitlab-rails-secret of `%s` has %s, which `%s` lacks or has with another value. What it encrypted would be "
                             "lost. Save this Secret of both, then give both the same file, as the README of the add-on `gitlab` says." % (
                                 cluster, quoted(other), first))
    return kept or document(token, signing)


def fields(text):
    """The fields of a file in the form of `document`. An empty one is a missing one: GitLab makes another key for it."""
    found = re.findall(r"^  (\w+):(.*(?:\n(?!  \w).*)*)", text, re.M)
    return {name: value.strip() for name, value in found if value.strip() not in ("", "null")}


def quoted(names):
    return ", ".join("`%s`" % name for name in names)


def document(token, signing):
    """In the order and the form of the job that makes these keys when nobody gives them."""
    def derived(name):
        return hmac.new(token.encode("utf-8"), ("gitlab " + name).encode("ascii"), hashlib.sha512).digest()

    def letters(name):
        return re.sub("[^A-Za-z0-9]", "", base64.b64encode(derived(name)).decode("ascii"))[:32]

    lines = ["production:"]
    lines += ["  %s: %s" % (name, derived(name).hex()) for name in HEX]
    lines += ["  %s: |" % SIGNING] + ["    " + line for line in signing.strip().split("\n")]
    for name in LISTS:
        lines += ["  %s:" % name, "    - " + letters(name)]
    return "\n".join(lines + ["  %s: %s" % (SALT, letters(SALT))])


def main(token, signing, *clusters):
    def read(file):
        with open(file, encoding="utf-8", newline="") as stream:
            return stream.read()

    if len(read(token)) < SHORTEST:
        sys.exit("The token for the keys is shorter than %d characters." % SHORTEST)
    secrets = {cluster: json.loads(read(file) or "null") for cluster, file in zip(clusters[::2], clusters[1::2])}
    try:
        print(wanted(secrets, read(token), read(signing)), end="")
    except ValueError as error:
        sys.exit(str(error))


if __name__ == "__main__":
    main(*sys.argv[1:])
