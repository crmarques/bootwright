import json
import os

from dasbus.typing import Str, get_variant

FILE = "/run/rhsm.json"


class SystemMessageBus:
    def get_proxy(self, *_, **__):
        return self

    def SetAll(self, settings, _):
        with open(FILE, "w") as stream:
            json.dump({name: value.unpack() for name, value in settings.items()}, stream)

    def Get(self, name, _):
        with open(FILE) as stream:
            return get_variant(Str, json.load(stream).get(name)) if os.path.exists(FILE) else None
