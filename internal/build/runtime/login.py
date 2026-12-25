"""The proof that a machine of others can be reached as declared, with the rights of root (MACHINES-109)."""

LIMIT = 60  # seconds: a machine that has just started may need them


def read(call):
    call.host(call.object["metadata"]["name"]).wait(limit=LIMIT)
    return call.answer("present")
