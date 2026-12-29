"""Gives the login of the bucket in the form that Velero reads. It has no effect."""

import re

from bootwright.call import Failure

# The gateway takes any region. With one in it, the OADP operator has nothing to add to the Secret.
FILE = """[default]
aws_access_key_id = %s
aws_secret_access_key = %s
region = us-east-1
"""


def program(call):
    name, bucket = call.inputs["values"]["bucketName"], call.inputs["objects"].get("bucket")
    if bucket and bucket != "Bucket/" + name:
        raise Failure("input.invalid", "`bucket` names %s, and `bucketName` is `%s`. Both have to be the same bucket." % (bucket, name))
    login = call.secret("storage", "username"), call.secret("storage", "password")
    if any(re.search(r"\s", one) for one in login):
        raise Failure("input.invalid", "The login of the input `storage` has a space or a new line. Velero could not read it.")
    call.output_secret("login", {"cloud": FILE % login})


def remove(call):
    """It has no effect."""


def runbook(call):
    variable = call.inputs["prefix"] + "_LOGIN_CLOUD"
    login = call.secret("storage", "username"), call.secret("storage", "password")
    return {"outputs": {"login": {"cloud": "${%s_FILE}" % variable}}, "instructions": [{
        "title": "Write the login for Velero", "makes": [variable], "run": 'cat "$FILES/cloud" > "${%s_FILE}"\n' % variable,
        "files": {"cloud": FILE % login},
        "about": "Velero reads the login of the bucket from a file of its own form."}]}
