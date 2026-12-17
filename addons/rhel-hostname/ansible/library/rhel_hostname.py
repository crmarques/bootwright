#!/usr/bin/python
"""Set and prove the static and kernel host name of one RHEL host."""

import os
import re
import subprocess

HOSTNAMECTL = "/usr/bin/hostnamectl"
ENVIRONMENT = {"PATH": "/usr/bin:/usr/sbin", "LC_ALL": "C"}
COMMAND_TIMEOUT = 30
LABEL = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?")


class Refusal(Exception):
    """A safe diagnostic that never carries host output."""

    def __init__(self, message, check="hostname"):
        super().__init__(message)
        self.check = check


def require(condition, message, check="hostname"):
    if not condition:
        raise Refusal(message, check)


def valid_hostname(value):
    return (isinstance(value, str) and 0 < len(value) <= 253
            and all(LABEL.fullmatch(label) for label in value.split(".")))


class Host:
    """The commands of one host; a test replaces both methods."""

    def run(self, argv):
        try:
            result = subprocess.run(argv, stdin=subprocess.DEVNULL, capture_output=True, timeout=COMMAND_TIMEOUT,
                                    env=dict(ENVIRONMENT), cwd="/", check=False)
        except (OSError, subprocess.TimeoutExpired) as exc:
            raise Refusal("A host command did not run", "command") from exc
        return result.returncode, result.stdout.decode("utf-8", "replace").strip()

    def names(self):
        code, static = self.run([HOSTNAMECTL, "--static"])
        require(code == 0, "The static host name is unreadable", "command")
        return os.uname().nodename, static


def observe(host, hostname):
    return "present" if host.names() == (hostname, hostname) else "absent"


def apply(host, hostname):
    if host.names() == (hostname, hostname):
        return False
    require(host.run([HOSTNAMECTL, "set-hostname", hostname])[0] == 0, "hostnamectl refused the name", "write")
    require(host.names() == (hostname, hostname), "The host does not report the new name", "unproved")
    return True


def main():
    from ansible.module_utils.basic import AnsibleModule

    module = AnsibleModule(argument_spec={
        "operation": {"required": True, "choices": ["observe", "apply"]},
        "hostname": {"required": True, "type": "str"},
    })
    operation = module.params["operation"]
    try:
        hostname = module.params["hostname"]
        require(valid_hostname(hostname), "Expected a DNS name of at most 253 characters with labels of at most 63", "input")
        require(os.geteuid() == 0, "The add-on needs root", "authority")
        host = Host()
        if operation == "observe":
            module.exit_json(observation=observe(host, hostname), changed=False)
        module.exit_json(changed=apply(host, hostname))
    except Refusal as error:
        if operation == "observe":
            module.exit_json(observation="unknown:" + error.check, changed=False)
        module.fail_json(msg=str(error))
    except Exception:
        if operation == "observe":
            module.exit_json(observation="unknown:hostname", changed=False)
        module.fail_json(msg="Cannot verify the host name. Inspect hostnamectl on the host.")


if __name__ == "__main__":
    main()
