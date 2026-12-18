"""The adapter's output: ansible-core's default, less what a no_log result raised.

ansible-core censors the result of a task under no_log but keeps the error,
warnings and deprecations the task raised, and its default callback prints them
whole: an assertion's templated message, a module error naming an argument and
a lookup or template error naming a value all reach the output that way. What
an adapter prints is retained on the promise that no_log keeps bound material
out of it (specs/security.md, Logs, output, and diagnostics), so this callback
prints what the default prints but those, for a censored result: a hidden task
that failed still reports that it failed, by its task name and ansible-core's
censored result, and nothing it said.

In a lifecycle run, which sets BOOTWRIGHT_STOP_RECORD, it also writes one
stopped record on the result channel for the first failure no rescue or
ignore_errors recovers: the task's name as written, its role, its host's
inventory name and whether it failed or was unreachable, so the runner can say
which task ended the run (specs/architecture.md, The adapter result protocol).
It writes what the task said only for an assertion or a fail in the open whose
raw message is literal text or the output of a diagnostic filter, bounded to
1024 printable characters (specs/cli/output.md, OUTPUT-33), and a failure to
write changes nothing.
"""

from __future__ import annotations

DOCUMENTATION = r"""
name: censored
type: stdout
short_description: The default output, less what a no_log result raised
version_added: "0.1.0"
description:
  - Prints what C(ansible.builtin.default) prints, except the error, warnings
    and deprecations of a result C(no_log) censors, which it leaves out.
  - A failed C(no_log) task still reports that it failed, by its task name and
    ansible-core's censored result.
  - In a lifecycle run it writes one stopped record naming the first task whose
    failure nothing recovers, with the message of an assertion or a fail in the
    open whose message is literal text or diagnostic filter output.
extends_documentation_fragment:
  - ansible.builtin.default_callback
  - ansible.builtin.result_format_callback
requirements:
  - set as the stdout callback in configuration
author:
  - Bootwright contributors (@crmarques)
"""

import os
import re

from ansible.plugins.callback.default import CallbackModule as DefaultCallbackModule
from ansible_collections.bootwright.core.plugins.module_utils.canonical_json import canonical

# What a result carries that the default prints outside its censored body.
RAISED = ("exception", "warnings", "deprecations")


# The result channel's descriptor, and the bounds Go's decoder holds a stopped
# record's members to (internal/adapterprotocol).
CHANNEL = 3
TASK_BOUND = 160
ROLE_BOUND = 128
HOST_BOUND = 253
MESSAGE_BOUND = 1024
TRUNCATED = "..."
TEMPLATE = re.compile(r"\{\{.*?\}\}|\{%.*?%\}|\{#.*?#\}", re.S)
UNNAMED = re.compile(r"[^A-Za-z0-9._-]")

# The tasks whose failure message the stopped record may carry, by the key the
# task names them under, and the argument that holds the message.
MESSAGES = {
    "ansible.builtin.assert": ("fail_msg", "msg"), "ansible.legacy.assert": ("fail_msg", "msg"), "assert": ("fail_msg", "msg"),
    "ansible.builtin.fail": ("msg",), "ansible.legacy.fail": ("msg",), "fail": ("msg",),
}
# The filters that print only text the collection holds, or text they bound and
# redact themselves (specs/cli/output.md, OUTPUT-33), with the one registered
# result each may read, the variables each may take as an argument and the shape
# of its output. Any other expression, input or argument keeps the message out
# of the record, and so does a message that does not have the template's shape,
# such as ansible-core's own error when the template could not be rendered.
DIAGNOSTIC_FILTERS = {
    "bootwright.core.disk_discovery_refusal": ("managedos_disk_discovery_result", (), r"disk discovery stopped during .+?"),
    "bootwright.core.listener_refusal": ("infrastructureservices_artifact_listener_fetch", (
        "infrastructureservices_artifact_listener_token", "infrastructureservices_artifact_listener_secret",
        "infrastructureservices_artifact_listener_subject", "infrastructureservices_artifact_listener_consequence"),
        r".+? could not be fetched through its artifact server listener.*?"),
    "bootwright.core.ssh_policy_refusal": ("managedos_install_anaconda_ssh_policy", (),
        r"the placement host SSH policy did not admit this installation's bound keys.*?"),
    "bootwright.core.installer_failure": ("managedos_install_anaconda_evidence", (), r"the installer stopped.*?"),
}
EXPRESSION = re.compile(r"\{\{(.*?)\}\}", re.S)
DIAGNOSED = re.compile(r"\s*([A-Za-z_][A-Za-z0-9_]*)\s*\|\s*([A-Za-z_][A-Za-z0-9_.]*)\s*(?:\((.*)\))?\s*", re.S)
LITERAL = re.compile(r"'[^'\\{}]*'" + r'|"[^"\\{}]*"')
NAMED = re.compile(r"([A-Za-z_][A-Za-z0-9_]*)(?:\s*\|\s*string)?")


def arguments_of(text):
    """The top-level arguments of a filter call, or None when they do not split."""
    parts, depth, quote, start = [], 0, "", 0
    for index, character in enumerate(text):
        if quote:
            quote = "" if character == quote else quote
        elif character in "'\"":
            quote = character
        elif character in "([":
            depth += 1
        elif character in ")]":
            depth -= 1
            if depth < 0:
                return None
        elif character == "," and depth == 0:
            parts.append(text[start:index].strip())
            start = index + 1
    if depth or quote:
        return None
    last = text[start:].strip()
    if last or parts:
        parts.append(last)
    return parts


def allowed(argument, names):
    """Whether one filter argument is a quoted literal or an allowed variable."""
    if LITERAL.fullmatch(argument):
        return True
    matched = NAMED.fullmatch(argument)
    return matched is not None and matched.group(1) in names


def diagnosed(template):
    """Whether a raw message is literal text or only diagnostic filter output."""
    if not isinstance(template, str) or "{%" in template or "{#" in template:
        return False
    rest = EXPRESSION.sub("", template)
    if "{{" in rest or "}}" in rest:
        return False
    for expression in EXPRESSION.findall(template):
        matched = DIAGNOSED.fullmatch(expression)
        if matched is None or matched.group(2) not in DIAGNOSTIC_FILTERS:
            return False
        source, names, _ = DIAGNOSTIC_FILTERS[matched.group(2)]
        if matched.group(1) != source:
            return False
        if matched.group(3) is not None:
            arguments = arguments_of(matched.group(3))
            if arguments is None or not all(allowed(argument, names) for argument in arguments):
                return False
    return True


def words(text):
    """A pattern for literal template text, whatever whitespace folding did to it."""
    parts = text.split()
    return r"\s*" + r"\s+".join(re.escape(part) for part in parts) + r"\s*" if parts else r"\s*"


def shaped(template, message):
    """Whether a rendered message has the shape its diagnosed template gives."""
    pattern, last = [], 0
    for expression in EXPRESSION.finditer(template):
        pattern.append(words(template[last:expression.start()]))
        pattern.append("(?:%s)" % DIAGNOSTIC_FILTERS[DIAGNOSED.fullmatch(expression.group(1)).group(2)][2])
        last = expression.end()
    pattern.append(words(template[last:]))
    return re.fullmatch("".join(pattern), message, re.S) is not None


def stop_message(task, result):
    """The failure message of an assertion or a fail the record may carry, or None."""
    if bool(task.no_log) or bool(result.get("_ansible_no_log")) or "censored" in result:
        return None
    raw = task._ds if isinstance(getattr(task, "_ds", None), dict) else {}
    template, kind = None, ""
    for action, keys in MESSAGES.items():
        arguments = raw.get(action)
        if isinstance(arguments, dict):
            template = next((arguments[key] for key in keys if key in arguments), None)
            kind = action.rsplit(".", 1)[-1]
            break
    message = result.get("msg")
    if template is None or not diagnosed(template) or not isinstance(message, str):
        return None
    # A failed condition names itself; a task that failed while templating
    # carries ansible-core's error, which may quote the operands.
    if kind == "assert" and not ("assertion" in result and "evaluated_to" in result):
        return None
    if kind == "fail" and "exception" in result:
        return None
    message = " ".join("".join(c if " " <= c <= "~" else " " for c in message).split())
    if not shaped(template, message):
        return None
    if len(message) > MESSAGE_BOUND:
        message = message[:MESSAGE_BOUND - len(TRUNCATED)] + TRUNCATED
    return message or None


def stop_record(task, host, kind, result=None):
    """The stopped record of a task's failure, or None when nothing names it."""
    raw = task._ds.get("name") if isinstance(getattr(task, "_ds", None), dict) else None
    name = TEMPLATE.sub("...", str(raw or task.action or ""))
    name = "".join(c if " " <= c <= "~" else "?" for c in name)[:TASK_BOUND].strip()
    host = str(host)
    if not name or not host or len(host) > HOST_BOUND or UNNAMED.search(host):
        return None
    record = {"host": host, "kind": kind, "phase": "stopped", "task": name}
    role = getattr(task, "_role", None)
    role = role.get_name() if role is not None else ""
    if role and len(role) <= ROLE_BOUND and not re.search(r"[^A-Za-z0-9._]", role):
        record["role"] = role
    message = stop_message(task, result) if kind == "failed" and isinstance(result, dict) else None
    if message:
        record["message"] = message
    return record


def recovered(task):
    """Whether the task sits in the body of a block whose rescue may recover it."""
    child, parent = task, getattr(task, "_parent", None)
    while parent is not None:
        body = getattr(parent, "block", None) or []
        if getattr(parent, "rescue", None) and any(getattr(entry, "_uuid", None) == child._uuid for entry in body):
            return True
        child, parent = parent, getattr(parent, "_parent", None)
    return False


def censored(result):
    """Whether no_log censors this result: by its task, or by the result itself."""
    return bool(result.task.no_log) or bool(result.result.get("_ansible_no_log")) or "censored" in result.result


class CallbackModule(DefaultCallbackModule):
    """ansible.builtin.default, printing nothing a censored result raised."""

    CALLBACK_VERSION = 2.0
    CALLBACK_TYPE = "stdout"
    CALLBACK_NAME = "bootwright.core.censored"

    _stopped = False

    def _stop(self, result, kind):
        if self._stopped or os.environ.get("BOOTWRIGHT_STOP_RECORD") != "1" or recovered(result._task):
            return
        self._stopped = True
        try:
            record = stop_record(result._task, result._host.get_name(), kind, result._result)
            if record is not None:
                os.write(CHANNEL, canonical(record) + b"\n")
        except Exception:  # pylint: disable=broad-exception-caught
            return

    def v2_runner_on_failed(self, result, ignore_errors=False):
        super().v2_runner_on_failed(result, ignore_errors=ignore_errors)
        if not ignore_errors:
            self._stop(result, "failed")

    def v2_runner_on_unreachable(self, result):
        super().v2_runner_on_unreachable(result)
        if not result._task.ignore_unreachable:
            self._stop(result, "unreachable")

    def _handle_warnings_and_exception(self, result):
        if censored(result):
            for key in RAISED:
                result.result.pop(key, None)
            return
        super()._handle_warnings_and_exception(result)
