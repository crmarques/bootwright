"""Writes a text into a file."""

import json
import os


def program(call):
    if not call.hosts["controller"].get("local"):
        raise RuntimeError("this is another machine")
    with open(call.inputs["config"]["file"], "w", encoding="utf-8") as stream:
        json.dump({"text": call.inputs["values"]["text"], "owner": call.mark}, stream)


def runbook(call):
    file, wanted = call.inputs["config"]["file"], {"text": call.inputs["values"]["text"], "owner": call.mark}
    if call.inputs["operation"] == "read":
        return {"instructions": [{"title": "Check the greeting", "about": "The file is there.", "run": '[ -e "%s" ]' % file}]}
    return {"instructions": [{"title": "Write the greeting", "about": "The file gets the text.",
                              "files": {"greeting.json": json.dumps(wanted)}, "run": 'cp -- "$FILES/greeting.json" "%s"' % file}]}


def read(call):
    return call.answer("present" if os.path.exists(call.inputs["config"]["file"]) else "absent")


def remove(call):
    if os.path.exists(call.inputs["config"]["file"]):
        os.remove(call.inputs["config"]["file"])
