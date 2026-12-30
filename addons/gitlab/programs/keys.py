"""The keys with which GitLab encrypts logins and tokens in its database, as the file `secrets.yml` that it reads.

All of them come from one token of the input. So they are the same again when everything is lost and built again. Only the key that
signs answers for other sites is a new one each time: nothing that is stored needs it. The program of the step uses this file, and
a person who follows the runbook runs the same file. So it needs only the standard library:

    python3 -I keys.py TOKEN_FILE SIGNING_KEY_FILE
"""

import base64
import hashlib
import hmac
import re
import sys

SHORTEST = 32  # characters of the token


def document(token, signing):
    """In the order and the form of the job that makes these keys when nobody gives them."""
    def derived(name):
        return hmac.new(token.encode("utf-8"), ("gitlab " + name).encode("ascii"), hashlib.sha512).digest()

    def letters(name):
        return re.sub("[^A-Za-z0-9]", "", base64.b64encode(derived(name)).decode("ascii"))[:32]

    lines = ["production:"]
    lines += ["  %s: %s" % (name, derived(name).hex()) for name in (
        "secret_key_base", "otp_key_base", "db_key_base", "encrypted_settings_key_base")]
    lines += ["  openid_connect_signing_key: |"] + ["    " + line for line in signing.strip().split("\n")]
    for name in ("active_record_encryption_primary_key", "active_record_encryption_deterministic_key"):
        lines += ["  %s:" % name, "    - " + letters(name)]
    name = "active_record_encryption_key_derivation_salt"
    return "\n".join(lines + ["  %s: %s" % (name, letters(name))])


def main(*files):
    texts = []
    for file in files:
        with open(file, encoding="utf-8", newline="") as stream:
            texts.append(stream.read())
    if len(texts[0]) < SHORTEST:
        sys.exit("The token for the keys is shorter than %d characters." % SHORTEST)
    print(document(*texts), end="")


if __name__ == "__main__":
    main(*sys.argv[1:])
