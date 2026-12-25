"""Reads the access log of the artifact server: the report of an installer, and what a machine read of its medium.

Each line is one JSON object with the members of SERVICES-81.
"""

import collections
import datetime
import errno
import json
import os
import stat
import time
import urllib.parse

from bootwright.call import Failure

Report = collections.namedtuple("Report", "stage message time")


class AccessLog:
    """The requests below one path of a publication. Only new lines are read each time."""

    def __init__(self, file, path):
        self.file, self.path = file, "/" + path.strip("/") + "/"
        self.reports = []
        self._read = collections.Counter()
        self._offset, self._inode = 0, None
        self._start = time.time()

    def poll(self):
        """Reads what is new. It gives the new reports `GET <path>/report/<stage>?<message>`, in their order. All of
        them are in `reports`."""
        # The server can write in this folder. So a link or a pipe there leads nowhere.
        try:
            descriptor = os.open(self.file, os.O_RDONLY | os.O_CLOEXEC | os.O_NOFOLLOW | os.O_NONBLOCK)
        except FileNotFoundError:
            return []
        except OSError as error:
            if error.errno != errno.ELOOP:
                raise
            raise self._no_file() from None
        now = os.fstat(descriptor)
        if not stat.S_ISREG(now.st_mode):
            os.close(descriptor)
            raise self._no_file()
        with open(descriptor, "rb") as stream:
            if now.st_ino != self._inode or now.st_size < self._offset:
                self._inode, self._offset = now.st_ino, 0
            stream.seek(self._offset)
            data = stream.read()
        data = data[:data.rfind(b"\n") + 1]
        self._offset += len(data)
        new = [report for report in map(self._line, data.splitlines()) if report]
        self.reports += new
        return new

    def _no_file(self):
        return Failure("build.failed", "The access log `%s` is a link or no ordinary file. Somebody changed it." % self.file)

    def _line(self, line):
        try:
            entry = json.loads(line)
            path, query = entry["path"], entry["query"]
            when = datetime.datetime.fromisoformat(entry["time"]).timestamp()
            status, size = int(entry["status"]), int(entry["bytes"])
        except (ValueError, KeyError, TypeError):
            return None
        if not path.startswith(self.path):
            return None
        name = path[len(self.path):]
        if name.startswith("report/"):
            return Report(name[len("report/"):], urllib.parse.unquote_plus(query), when)
        # The core itself fetches one byte before the start (SERVICES-41). That is no reader.
        if status in (200, 206) and size > 1:
            self._read[name] += size
        return None

    def bytes_read(self, name):
        """How many bytes of the file `name` were sent at least. The server can leave small reads out of the log
        (SERVICES-82), and a controller can read a part several times. So it shows that something reads, not how much
        is left."""
        self.poll()
        return self._read[name]

    def must_be_read(self, name, limit=900):
        """Raises `calls.medium-not-read` when nothing read the medium within `limit` seconds since this object was
        made (CALLS-27). Any report proves the start as well."""
        if not self.bytes_read(name) and not self.reports and time.time() - self._start > limit:
            raise Failure("calls.medium-not-read", "Nothing read the medium within %d minutes after the start." % (limit // 60))
