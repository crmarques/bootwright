"""The runbook of one machine, and a person who follows it: what the tests of the runbook share."""

import re

from fake import PASSWORD, Case, main

from bootwright.testing import Runbook

UNIT = "Machine/store-01"
PROVE, INSERT, START, WAIT, EJECT, POWER, CHECK = (
    "Check that this is the declared machine", "Put the medium into the machine", "Start the machine from the medium",
    "Wait until the machine is off", "Take the install medium out", "Turn the machine on", "Check the machine")


class Pages(Case):
    def setUp(self):
        super().setUp()
        # `bash` waits in real time.
        self.bmc.power_delay, self.bmc.eject_delay, self.bmc.fetch_delay = 0.2, 0.1, 0.3

    def book(self, *operations, tls=None, name="first", trust=True, only=None):
        """The blocks of these operations. With `only` it is that one block, as if those before it had been followed."""
        self.tls = tls or self.tls
        medium = {"file": "/install.iso", "url": self.url(name), "trustBundle": self.cert.read_text() if trust else ""}
        given = {"start": {"medium": medium}, "power": {"state": "on"}, "off": {"until": "off"}}
        call = self.call("read")
        self.addCleanup(call._folder.cleanup)
        book, record = Runbook(visible=("extension", "verification", "state", "until")), dict(self.record)
        for operation in operations:
            made = book.ask(main.runbook, "read" if operation == "off" else operation, UNIT, spec=call.spec, objects=call.objects,
                            inputs=given.get(operation, {}), record=record, secrets={
                                "bmc-login": {"username": "operator", "password": PASSWORD},
                                "bmc-ca": {"ca.crt": self.cert.read_text()}, "other-ca": {"ca.crt": self.other_cert.read_text()}})
            record.update(made["outputs"])
        if only:
            book.blocks = [block for block in book.blocks if block[0] == only]
            book.values["STORE_01_MEDIUM"] = main.mark_of(medium["url"])
        return book

    def follow(self, book, patience=None, **how):
        """The text of each block that failed, by its title. Nothing that is printed holds a secret. With `patience`,
        `retry` waits only so many seconds for what never comes."""
        blocks = book.blocks
        if patience is not None:
            def short(text):
                return re.sub(r"\bretry \d+", "retry %d" % patience, text)
            book.blocks = [(title, short(run), dict(files, **{"bmc.sh": short(files["bmc.sh"])}), *more)
                           for title, run, files, *more in blocks]
        failed = book.follow(**how)
        book.blocks = blocks
        for _, text in book.printed:
            for private in (PASSWORD, "install.iso", "free text"):
                self.assertNotIn(private, text)
        return dict(failed)

    def followed(self, *operations, **how):
        self.assertEqual({}, self.follow(self.book(*operations), **how))

    def stopped(self, title, said, *operations, **more):
        """This block stops and says why."""
        failed = self.follow(self.book(*operations, only=title, **more), patience=0)
        self.assertIn(title, failed)
        self.assertRegex(re.sub(r"\s+", " ", failed[title]), said)
        self.assertNotIn("\nok\n", failed[title])

    def installed(self):
        """What the record has after `start`. The installer is done and has turned the machine off."""
        self.run_operation("create")
        self.start()
        self.bmc.power = "Off"
        self.bmc.effects.clear()
