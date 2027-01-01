#!/usr/bin/env python3
"""Foreground-controlling-terminal regressions; uses mocked CLI test fixtures."""

import argparse
import codecs
import errno
import fcntl
import json
import os
import pty
import re
import select
import signal
import struct
import tempfile
import termios
import time
import unicodedata


def cell_width(char):
    if unicodedata.combining(char):
        return 0
    return 2 if unicodedata.east_asian_width(char) in {"W", "F"} else 1


class Screen:
    """Small terminal screen model for Bubble Tea v2's differential renderer."""

    def __init__(self, rows, cols):
        self.rows, self.cols = rows, cols
        self.grid = [[" "] * cols for _ in range(rows)]
        self.row = self.col = 0
        self.saved = (0, 0)
        self.pending = ""

    def clear(self):
        self.grid = [[" "] * self.cols for _ in range(self.rows)]

    def scroll_up(self, count=1):
        for _ in range(count):
            self.grid.pop(0)
            self.grid.append([" "] * self.cols)

    def linefeed(self):
        self.row += 1
        if self.row >= self.rows:
            self.scroll_up()
            self.row = self.rows - 1

    def put(self, char):
        width = cell_width(char)
        if width == 0:
            previous = max(0, self.col - 1)
            self.grid[self.row][previous] += char
            return
        if self.col + width > self.cols:
            self.col = 0
            self.linefeed()
        self.grid[self.row][self.col] = char
        if width == 2:
            self.grid[self.row][self.col + 1] = None
        self.col += width

    def csi(self, params, final):
        if params and params[0] in "?>=!" or "$" in params:
            return
        values = []
        for part in params.split(";"):
            values.append(int(part) if part.isdigit() else 0)

        def value(index, default=0):
            return values[index] if index < len(values) else default

        if final in {"H", "f"}:
            self.row = min(max(0, value(0, 1) - 1), self.rows - 1)
            self.col = min(max(0, value(1, 1) - 1), self.cols - 1)
        elif final == "G":
            self.col = min(max(0, value(0, 1) - 1), self.cols - 1)
        elif final == "d":
            self.row = min(max(0, value(0, 1) - 1), self.rows - 1)
        elif final == "A":
            self.row = max(0, self.row - max(1, value(0, 1)))
        elif final == "B":
            self.row = min(self.rows - 1, self.row + max(1, value(0, 1)))
        elif final == "C":
            self.col = min(self.cols - 1, self.col + max(1, value(0, 1)))
        elif final == "D":
            self.col = max(0, self.col - max(1, value(0, 1)))
        elif final == "E":
            self.row = min(self.rows - 1, self.row + max(1, value(0, 1)))
            self.col = 0
        elif final == "F":
            self.row = max(0, self.row - max(1, value(0, 1)))
            self.col = 0
        elif final == "J":
            if value(0) in {2, 3}:
                self.clear()
            elif value(0) == 0:
                for column in range(self.col, self.cols):
                    self.grid[self.row][column] = " "
                for row in range(self.row + 1, self.rows):
                    self.grid[row] = [" "] * self.cols
            elif value(0) == 1:
                for row in range(self.row):
                    self.grid[row] = [" "] * self.cols
                for column in range(self.col + 1):
                    self.grid[self.row][column] = " "
        elif final == "K":
            if value(0) == 0:
                for column in range(self.col, self.cols):
                    self.grid[self.row][column] = " "
            elif value(0) == 1:
                for column in range(self.col + 1):
                    self.grid[self.row][column] = " "
            elif value(0) == 2:
                self.grid[self.row] = [" "] * self.cols
        elif final == "X":
            for column in range(self.col, min(self.cols, self.col + max(1, value(0, 1)))):
                self.grid[self.row][column] = " "
        elif final == "P":
            count = max(1, value(0, 1))
            row = self.grid[self.row]
            self.grid[self.row] = row[: self.col] + row[self.col + count :] + [" "] * count
        elif final == "@":
            count = max(1, value(0, 1))
            row = self.grid[self.row]
            self.grid[self.row] = row[: self.col] + [" "] * count + row[self.col :]
            self.grid[self.row] = self.grid[self.row][: self.cols]
        elif final == "L":
            count = max(1, value(0, 1))
            for _ in range(count):
                self.grid.insert(self.row, [" "] * self.cols)
                self.grid.pop()
        elif final == "M":
            count = max(1, value(0, 1))
            for _ in range(count):
                self.grid.pop(self.row)
                self.grid.append([" "] * self.cols)
        elif final == "S":
            self.scroll_up(max(1, value(0, 1)))
        elif final == "s":
            self.saved = (self.row, self.col)
        elif final == "u":
            self.row, self.col = self.saved

    def feed(self, text):
        self.pending += text
        index, length = 0, len(self.pending)
        while index < length:
            char = self.pending[index]
            if char == "\x1b":
                if index + 1 >= length:
                    break
                marker = self.pending[index + 1]
                if marker == "[":
                    end = index + 2
                    while end < length and not ("@" <= self.pending[end] <= "~"):
                        end += 1
                    if end >= length:
                        break
                    self.csi(self.pending[index + 2 : end], self.pending[end])
                    index = end + 1
                elif marker == "]":
                    end = index + 2
                    while end < length:
                        if self.pending[end] == "\x07":
                            end += 1
                            break
                        if self.pending[end] == "\x1b" and end + 1 < length and self.pending[end + 1] == "\\":
                            end += 2
                            break
                        end += 1
                    else:
                        break
                    index = end
                else:
                    index += 2
            elif char == "\r":
                self.col = 0
                index += 1
            elif char == "\n":
                self.linefeed()
                index += 1
            elif char == "\b":
                self.col = max(0, self.col - 1)
                index += 1
            elif char == "\t":
                self.col = min(self.cols - 1, (self.col // 8 + 1) * 8)
                index += 1
            elif ord(char) < 0x20 or ord(char) == 0x7f:
                index += 1
            else:
                self.put(char)
                index += 1
        self.pending = self.pending[index:]

    def text(self):
        lines = []
        for row in self.grid:
            lines.append("".join(cell for cell in row if cell is not None).rstrip())
        return "\n".join(lines)


class Terminal:
    def __init__(self, binary, mode, cycles=1, returns=True, sessions=2, test_name="TestNearbyCLITerminalHelper", extra_env=None):
        self.output = bytearray()
        self.answered_query_ends = set()
        self.queries_allowed = True
        self.status = None
        self.sessions = sessions
        self.screen = Screen(32, 110)
        self.screen_decoder = codecs.getincrementaldecoder("utf-8")(errors="ignore")
        self.screen_bytes = 0
        self.displayed_screens = []
        self.screen_before_send = {}
        self.master, slave = pty.openpty()
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 32, 110, 0, 0))
        self.original = termios.tcgetattr(slave)
        self.pid = os.fork()
        if self.pid == 0:
            os.close(self.master)
            os.setsid()
            fcntl.ioctl(slave, termios.TIOCSCTTY, 0)
            for fd in (0, 1, 2):
                os.dup2(slave, fd)
            if slave > 2:
                os.close(slave)
            os.tcsetpgrp(0, os.getpgrp())
            env = {
                "TERM": "xterm-256color",
                "AEROLATCH_TUI_TEST": mode,
                "AEROLATCH_TUI_CYCLES": str(cycles),
                "AEROLATCH_TUI_RETURN": "1" if returns else "0",
            }
            if extra_env:
                env.update(extra_env)
            os.execve(binary, [binary, "-test.run=^" + test_name + "$", "-test.v"], env)
        os.close(slave)

    def update_screen(self):
        if len(self.output) <= self.screen_bytes:
            return
        chunk = bytes(self.output[self.screen_bytes :])
        self.screen_bytes = len(self.output)
        self.screen.feed(self.screen_decoder.decode(chunk, final=False))
        text = self.screen.text()
        if not self.displayed_screens or self.displayed_screens[-1] != text:
            self.displayed_screens.append(text)

    def answer_queries(self):
        # Bubble Tea v2 does not issue v1's package-init OSC 10/11 color query.
        # It sends its own startup DECRQM/keyboard queries plus DA1 when draining
        # pending replies at shutdown; answer protocol queries promptly so the
        # terminal remains responsive and shutdown does not wait for the 500ms
        # query-drain timeout. Keep the OSC 10/11 guard for color-query regressions.
        pattern = re.compile(
            rb"\x1b\](?P<color>10|11);\?(?:\x07|\x1b\\)"
            rb"|\x1b\[\?u"
            rb"|\x1b\[c"
            rb"|\x1b\[\?(?P<mode>2026|2027)\$p"
        )
        for match in pattern.finditer(self.output):
            if match.end() in self.answered_query_ends:
                continue
            self.answered_query_ends.add(match.end())
            if match.group("color"):
                assert self.queries_allowed, "Blocking terminal colour query after UI startup"
                code = match.group("color")
                rgb = b"ffff/ffff/ffff" if code == b"10" else b"0000/0000/0000"
                os.write(self.master, b"\x1b]" + code + b";rgb:" + rgb + b"\x07\x1b[1;1R")
            elif match.group(0) == b"\x1b[?u":
                os.write(self.master, b"\x1b[?0u")
            elif match.group(0) == b"\x1b[c":
                # Primary Device Attributes (not sixel-capable); completes the
                # shutdown drain immediately instead of waiting the 500ms bound.
                os.write(self.master, b"\x1b[?62;2c")
            elif match.group("mode"):
                os.write(self.master, b"\x1b[?" + match.group("mode") + b";0$y")

    def pump(self):
        if select.select([self.master], [], [], 0.02)[0]:
            try:
                self.output.extend(os.read(self.master, 65536))
            except OSError as error:
                if error.errno != errno.EIO:
                    raise
        self.update_screen()
        self.answer_queries()
        if self.status is None:
            pid, status = os.waitpid(self.pid, os.WNOHANG)
            if pid:
                self.status = status

    def wait(self, token, start=0):
        needle = token.decode()
        before = self.screen_before_send.get(start) if start else None
        deadline = time.monotonic() + 4
        while True:
            self.pump()
            screen_now = self.screen.text()
            new_screen = needle in screen_now and (start == 0 or screen_now != before)
            if token in self.output[start:] or new_screen:
                return
            assert self.status is None and time.monotonic() < deadline, (
                f"Missing {token!r}: raw={bytes(self.output)!r} screen={screen_now!r}"
            )

    def mark(self):
        self.pump()
        return (len(self.output), self.screen.text())

    def wait_after(self, token, mark, forbidden=None, timeout=4):
        needle = token.decode()
        forbidden_needle = forbidden.decode() if forbidden is not None else None
        output_offset, previous_screen = mark
        deadline = time.monotonic() + timeout
        while True:
            self.pump()
            screen_now = self.screen.text()
            fresh_output = bytes(self.output[output_offset:])
            screen_allowed = forbidden_needle is None or forbidden_needle not in screen_now
            fresh_ok = token in fresh_output and screen_allowed
            screen_ok = needle in screen_now and screen_now != previous_screen and screen_allowed
            if fresh_ok or screen_ok:
                return
            assert self.status is None and time.monotonic() < deadline, (
                f"Missing fresh {token!r} after output offset {output_offset} "
                f"(forbidden={forbidden!r}): raw={fresh_output!r} screen={screen_now!r}"
            )

    def wait_absent(self, token, start=0):
        needle = token.decode()
        deadline = time.monotonic() + 4
        while True:
            self.pump()
            screen_now = self.screen.text()
            if needle not in screen_now:
                return
            assert self.status is None and time.monotonic() < deadline, (
                f"Still present {token!r}: screen={screen_now!r}"
            )

    def send(self, keys):
        offset = len(self.output)
        self.screen_before_send[offset] = self.screen.text()
        os.write(self.master, keys)
        return offset

    def resize(self, cols, rows):
        fcntl.ioctl(self.master, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
        os.kill(self.pid, signal.SIGWINCH)
        self.screen = Screen(rows, cols)
        self.screen_bytes = len(self.output)
        self.displayed_screens = []

    def ever_displayed(self, token):
        needle = token.decode()
        return (
            token in self.output
            or needle in self.screen.text()
            or any(needle in frame for frame in self.displayed_screens)
        )

    def finish(self, keys=b"q", marker=b"CLI_NEARBY_LIFECYCLE_OK"):
        started = time.monotonic()
        self.send(keys)
        while self.status is None and time.monotonic() - started < 2:
            self.pump()
        assert self.status == 0, f"Quit stalled or failed: {bytes(self.output)!r}"
        assert time.monotonic() - started < 1, "Quit waited on network/cooldown/rendering"
        self.pump()
        assert marker in self.output, bytes(self.output)
        assert termios.tcgetattr(self.master) == self.original, "TTY settings not restored"
        # Each scenario owns a fixed number of full-screen sessions regardless of switches.
        assert self.output.count(b"\x1b[?1049h") == self.sessions, "View switch restarted terminal"
        assert self.output.count(b"\x1b[?1049l") == self.sessions, "Alternate screen not restored"

    def finish_auto(self):
        started = time.monotonic()
        while self.status is None and time.monotonic() - started < 5:
            self.pump()
        assert self.status == 0, f"Replay did not exit cleanly: {bytes(self.output)!r}"
        for _ in range(5):
            self.pump()
        assert b"CLI_TRACK_LIFECYCLE_OK" in self.output, bytes(self.output)
        assert termios.tcgetattr(self.master) == self.original, "TTY settings not restored"
        assert self.output.count(b"\x1b[?1049h") == 1, "Track replay did not enter one alternate screen"
        assert self.output.count(b"\x1b[?1049l") == 1, "Alternate screen not restored"

    def close(self):
        if self.status is None:
            try:
                os.kill(self.pid, signal.SIGKILL)
                os.waitpid(self.pid, 0)
            except ProcessLookupError:
                pass
        os.close(self.master)


def track_record_scenario(binary, name):
    terminal = Terminal(binary, "track-record", sessions=1, test_name="TestTrackCLITerminalHelper")
    try:
        terminal.wait(b"AEROLATCH / TRACK")
        terminal.queries_allowed = False
        terminal.wait(b"TEST123")
        # With --record active, r must not start a second interactive recording.
        terminal.send(b"r")
        terminal.finish(marker=b"CLI_TRACK_LIFECYCLE_OK")
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def track_interactive_record_scenario(binary, name):
    terminal = Terminal(binary, "track-interactive-record", sessions=1, test_name="TestTrackCLITerminalHelper")
    try:
        terminal.wait(b"AEROLATCH / TRACK")
        terminal.queries_allowed = False
        terminal.wait(b"TEST123")
        start = terminal.send(b"r")
        terminal.wait(b"REC abc001.ndjson", start)
        start = terminal.send(b"r")
        terminal.wait(b"Recording stopped: abc001.ndjson", start)
        start = terminal.send(b"r")
        terminal.wait(b"Recording failed:", start)
        terminal.finish(marker=b"CLI_TRACK_INTERACTIVE_RECORD_OK")
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def track_web_scenario(binary, name):
    terminal = Terminal(binary, "track-web", sessions=1, test_name="TestTrackCLITerminalHelper")
    try:
        terminal.wait(b"AEROLATCH / TRACK")
        terminal.queries_allowed = False
        terminal.wait(b"TEST123")
        start = terminal.send(b"w")
        terminal.wait(b"Web view: http://127.0.0.1", start)
        terminal.finish(marker=b"CLI_TRACK_WEB_OK")
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def track_replay_scenario(binary, name):
    terminal = Terminal(binary, "track-replay", sessions=1, test_name="TestTrackCLITerminalHelper")
    try:
        terminal.wait(b"AEROLATCH / TRACK")
        terminal.queries_allowed = False
        terminal.finish_auto()
        final_frames = [
            frame for frame in terminal.displayed_screens
            if "REPLAYFINAL" in frame and "SE-FINAL" in frame and "STOPPED" in frame
        ]
        assert final_frames, "final TUI snapshot and STOPPED frame were not rendered before exit"
        assert not terminal.ever_displayed(b"CLOCK SKEW"), "compressed playback produced a false clock-skew state"
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def scenario(binary, name, mode, cycles=1, returns=True, quit_key=b"q"):
    terminal = Terminal(binary, mode, cycles, returns)
    try:
        terminal.wait(b"CHOOSE LOCATION")
        terminal.queries_allowed = False
        start = terminal.send(b"j\r")
        terminal.wait(b"AEROLATCH / NEARBY", start)
        identity = b"SAS1021" if mode.startswith("nearby-cli-swedavia") else b"TEST123"
        terminal.wait(identity, start)
        for _ in range(cycles):
            start = terminal.send(b"\r")
            terminal.wait(b"AEROLATCH / TRACK", start)
            terminal.wait(identity, start)  # selected identity appears immediately
            if mode == "nearby-cli-slow":
                terminal.wait(b"Fetching aircraft", start)
                terminal.wait(b"NOT CURRENT", start)
            elif mode == "nearby-cli-cooldown":
                terminal.wait(b"rate limit reached", start)
            elif mode == "nearby-cli-swedavia":
                terminal.wait(b"AIRPORT ROUTE", start)
                terminal.wait(b"Scheduled ", start)
                terminal.wait(b"Arrived ", start)
                terminal.wait(b"Airport: LANDED", start)
                terminal.wait(b"NOT VISIBLE", start)
                terminal.wait(b"https://www.swedavia.se", start)
                assert not terminal.ever_displayed(b"Arrival actual:"), "legacy primary airport line exposed"
            elif mode == "nearby-cli-swedavia-slow":
                terminal.wait(b"Swedavia: checking", start)
                terminal.wait(b"NOT VISIBLE", start)
            elif mode == "nearby-cli-swedavia-off":
                terminal.wait(b"Swedavia: off", start)
                terminal.wait(b"NOT VISIBLE", start)
            else:
                terminal.wait(b"ARN", start)
                terminal.wait(b"LHR", start)
                terminal.wait(b"ROUGH TOUCHDOWN", start)
                terminal.wait(b"straight line", start)
                terminal.wait(b"ARRIVAL", start)
                terminal.wait(b"Airborne", start)
            if returns:
                started = time.monotonic()
                start = terminal.send(b"\x1b")
                terminal.wait(b"AEROLATCH / NEARBY", start)
                assert time.monotonic() - started < 1, "Esc waited on network/route lookup"
                if mode != "nearby-cli-cooldown":
                    terminal.wait(identity, start)
        terminal.finish(quit_key)
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()



def nearby_map_scenario(binary, name):
    terminal = Terminal(binary, "nearby-cli-map", cycles=1, sessions=2)
    try:
        terminal.wait(b"CHOOSE LOCATION")
        terminal.queries_allowed = False
        start = terminal.send(b"j\r")
        terminal.wait(b"AEROLATCH / NEARBY", start)
        terminal.wait(b"TEST123", start)
        terminal.wait(b"AIRCRAFT / NEAREST FIRST", start)
        assert b"Map \xc2\xb7 25 nm search radius" not in terminal.output[start:], "Map rendered before toggle"
        assert b"[m] Map" in terminal.output[start:], "List footer missing Map hint"

        start = terminal.send(b"m")
        terminal.wait(b"Map \xc2\xb7 25 nm search radius", start)
        terminal.wait(b"[m] List", start)
        terminal.wait(b"TEST123", start)
        terminal.wait(b"Scale ", start)
        assert b"Cambridge \xc2\xb7 reference" not in terminal.output[start:], "on-map reference label rendered"

        for keys in (b"l", b"h", b"k", b"j", b"+", b"-", b"+", b"0"):
            start = terminal.send(keys)
            terminal.wait(b"Map \xc2\xb7 25 nm search radius", start)

        start = terminal.send(b"\t")
        terminal.wait(b"[TEST456]", start)
        start = terminal.send(b"\x1b[Z")
        terminal.wait(b"[TEST123]", start)

        start = terminal.send(b"?")
        terminal.wait(b"NEARBY HELP", start)
        terminal.wait(b"Natural Earth", start)
        terminal.wait(b"Scale reflects current zoom", start)
        terminal.wait(b"Nerd Fonts are not required", start)
        start = terminal.send(b"\x1b")
        terminal.wait(b"Map \xc2\xb7 25 nm search radius", start)

        start = terminal.send(b"\r")
        terminal.wait(b"AEROLATCH / TRACK", start)
        terminal.wait(b"TEST123", start)
        terminal.wait(b"ARN", start)
        start = terminal.send(b"\x1b")
        terminal.wait(b"Map \xc2\xb7 25 nm search radius", start)
        terminal.wait(b"TEST123", start)
        start = terminal.send(b"m")
        terminal.wait(b"AIRCRAFT / NEAREST FIRST", start)
        terminal.wait(b"[m] Map", start)
        terminal.finish()
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def replay_map_scenario(binary, name):
    terminal = Terminal(binary, "nearby-replay", sessions=1)
    try:
        terminal.wait(b"AEROLATCH / NEARBY")
        terminal.queries_allowed = False
        terminal.wait(b"REPLAY1")
        start = terminal.send(b"m")
        terminal.wait(b"Map \xc2\xb7 25 nm search radius", start)
        terminal.wait(b"Scale ", start)
        terminal.wait(b"REPLAY1", start)
        assert b"Replay fixture \xc2\xb7 reference" not in terminal.output[start:], "replay on-map reference label rendered"
        start = terminal.send(b"+")
        terminal.wait(b"Map \xc2\xb7 25 nm search radius", start)
        terminal.wait(b"Scale ", start)
        start = terminal.send(b"0")
        terminal.wait(b"Map \xc2\xb7 25 nm search radius", start)
        start = terminal.send(b"?")
        terminal.wait(b"Enter unavailable in replay", start)
        terminal.wait(b"Scale reflects current zoom", start)
        start = terminal.send(b"\x1b")
        terminal.wait(b"Map \xc2\xb7 25 nm search radius", start)
        start = terminal.send(b"m")
        terminal.wait(b"AIRCRAFT / NEAREST FIRST", start)
        terminal.send(b"r")
        terminal.finish()
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def track_map_live_scenario(binary, name, mode="track-map-live", photo=False):
    terminal = Terminal(binary, mode, sessions=1, test_name="TestTrackCLITerminalHelper")
    try:
        terminal.wait(b"AEROLATCH / TRACK")
        terminal.queries_allowed = False
        terminal.wait(b"TEST123")
        terminal.wait(b"CPH")
        terminal.wait(b"ARN")
        assert b"MAP STATUS" not in terminal.output, "Track Map rendered before m toggle"
        start = terminal.send(b"?")
        terminal.wait(b"[m] Switch to Map view", start)
        start = terminal.send(b"\x1b")
        terminal.wait(b"AEROLATCH / TRACK", start)
        start = terminal.send(b"m")
        terminal.wait(b"MAP STATUS", start)
        terminal.wait(b"[m] Track", start)
        terminal.wait(b"[\xe2\x86\x90\xe2\x86\x91\xe2\x86\x93\xe2\x86\x92] Pan", start)
        terminal.wait(b"[+/-] Zoom", start)
        terminal.wait(b"Scale ", start)
        terminal.wait(b"Dashed = reference", start)
        assert b"\xe2\x8a\x95" not in terminal.output[start:], "Track Map rendered reference crosshair"
        start = terminal.send(b"f")
        terminal.wait(b"FOLLOWING", start)
        start = terminal.send(b"+")
        terminal.wait(b"MAP STATUS", start)
        start = terminal.send(b"l")
        terminal.wait_absent(b"FOLLOWING", start)
        start = terminal.send(b"f")
        terminal.wait(b"FOLLOWING", start)
        start = terminal.send(b"0")
        terminal.wait_absent(b"FOLLOWING", start)
        for keys in (b"l", b"h", b"k", b"j", b"+", b"-", b"+", b"0"):
            start = terminal.send(keys)
            terminal.wait(b"MAP STATUS", start)
        start = terminal.send(b"?")
        terminal.wait(b"TRACK MAP", start)
        terminal.wait(b"[m] Switch to Track view", start)
        terminal.wait(b"Pan map", start)
        terminal.wait(b"Scale: AEQD scale is exact radially", start)
        terminal.wait(b"not a flown or historical", start)
        terminal.wait(b"[f] Follow aircraft", start)
        assert b"\xe2\x8a\x95" not in terminal.output[start:], "Track Map help rendered crosshair"
        start = terminal.send(b"m")
        terminal.send(b"\x1b")
        terminal.wait(b"MAP STATUS", start)
        start = terminal.send(b"m")
        terminal.wait(b"RECENT EVENTS", start)
        terminal.wait(b"[m] Map", start)
        start = terminal.send(b"m")
        terminal.wait(b"MAP STATUS", start)
        if photo:
            start = terminal.send(b"?")
            terminal.wait(b"TRACK MAP", start)
            assert b"AIRCRAFT PHOTO" not in terminal.output[start:], "Map help showed photo section with --photo"
            start = terminal.send(b"\x1b")
            terminal.wait(b"MAP STATUS", start)
        else:
            start = terminal.send(b"r")
            terminal.wait(b"REC TEST123.ndjson", start)
            terminal.wait(b"[r] Stop Recording", start)
            start = terminal.send(b"r")
            terminal.wait(b"[r] Record", start)
            terminal.wait_absent(b"REC TEST123.ndjson", start)
            start = terminal.send(b"w")
            start = terminal.send(b"m")
            terminal.wait(b"Web view: http://127.0.0.1", start)
            terminal.wait(b"RECENT EVENTS", start)
            start = terminal.send(b"m")
            terminal.wait(b"MAP STATUS", start)
        terminal.finish(marker=b"CLI_TRACK_MAP_OK")
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def track_map_return_record_web_scenario(binary, name):
    terminal = Terminal(binary, "nearby-cli-map-record", cycles=1, sessions=2)
    try:
        terminal.wait(b"CHOOSE LOCATION")
        terminal.queries_allowed = False
        start = terminal.send(b"j\r")
        terminal.wait(b"AEROLATCH / NEARBY", start)
        terminal.wait(b"TEST123", start)
        start = terminal.send(b"\r")
        terminal.wait(b"AEROLATCH / TRACK", start)
        terminal.wait(b"TEST123", start)
        terminal.wait(b"ARN", start)
        start = terminal.send(b"m")
        terminal.wait(b"MAP STATUS", start)
        terminal.wait(b"[m] Track", start)
        terminal.wait(b"Scale ", start)
        assert b"\xe2\x8a\x95" not in terminal.output[start:], "Track detail Map rendered crosshair"
        start = terminal.send(b"r")
        terminal.wait(b"REC abc001.ndjson", start)
        start = terminal.send(b"r")
        terminal.wait_absent(b"REC abc001.ndjson", start)
        start = terminal.send(b"w")
        start = terminal.send(b"m")
        terminal.wait(b"Web view: http://127.0.0.1", start)
        terminal.wait(b"RECENT EVENTS", start)
        start = terminal.send(b"m")
        terminal.wait(b"MAP STATUS", start)
        start = terminal.send(b"\x1b")
        terminal.wait(b"AEROLATCH / NEARBY", start)
        terminal.wait(b"AIRCRAFT / NEAREST FIRST", start)
        terminal.wait(b"TEST123", start)
        terminal.finish()
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def track_map_replay_scenario(binary, name, extra_env=None, expect_canvas=False, expect_no_color=False):
    terminal = Terminal(binary, "track-map-replay", sessions=1, test_name="TestTrackCLITerminalHelper", extra_env=extra_env)
    try:
        terminal.wait(b"AEROLATCH / TRACK")
        terminal.queries_allowed = False
        terminal.wait(b"REPLAY1")
        terminal.wait(b"CPH")
        terminal.wait(b"ARN")
        if expect_canvas:
            assert re.search(rb"\x1b\[[0-9;]*48;", terminal.output), "replay Map theme did not emit canvas background"
        start = terminal.send(b"?")
        terminal.wait(b"[m] Switch to Map view", start)
        start = terminal.send(b"\x1b")
        terminal.wait(b"AEROLATCH / TRACK", start)
        start = terminal.send(b"m")
        terminal.wait(b"MAP STATUS", start)
        terminal.wait(b"[m] Track", start)
        terminal.wait(b"Scale ", start)
        terminal.wait(b"Dashed = reference", start)
        assert b"\xe2\x8a\x95" not in terminal.output[start:], "replay Track Map rendered crosshair"
        for keys in (b"l", b"j", b"+", b"0"):
            start = terminal.send(keys)
            terminal.wait(b"MAP STATUS", start)
        start = terminal.send(b"?")
        terminal.wait(b"TRACK MAP", start)
        terminal.wait(b"[m] Switch to Track view", start)
        terminal.wait(b"[f] Follow aircraft", start)
        terminal.wait(b"Scale: AEQD scale is exact radially", start)
        if expect_no_color:
            assert not re.search(rb"\x1b\[[0-9;]*(?:38|48);", terminal.output[start:]), "NO_COLOR replay Map leaked color SGR"
        start = terminal.send(b"\x1b")
        terminal.wait(b"MAP STATUS", start)
        if expect_canvas:
            start = terminal.send(b"T")
            terminal.wait(b"THEME PICKER", start)
            terminal.wait(b"Applied: Dracula", start)
            start = terminal.send(b"\x1b")
            terminal.wait(b"MAP STATUS", start)
        terminal.finish(marker=b"CLI_TRACK_LIFECYCLE_OK")
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def track_map_follow_replay_scenario(binary, name, extra_env=None, expect_no_color=False):
    terminal = Terminal(binary, "track-map-follow-replay", sessions=1, test_name="TestTrackCLITerminalHelper", extra_env=extra_env)
    try:
        terminal.wait(b"AEROLATCH / TRACK")
        terminal.queries_allowed = False
        terminal.wait(b"REPLAY1")
        terminal.wait(b"CPH")
        terminal.wait(b"ARN")
        start = terminal.send(b"?")
        terminal.wait(b"[m] Switch to Map view", start)
        start = terminal.send(b"\x1b")
        terminal.wait(b"AEROLATCH / TRACK", start)
        map_start = terminal.send(b"m")
        terminal.wait(b"MAP STATUS", map_start)
        terminal.wait(b"[f] Follow", map_start)
        terminal.wait(b"Dashed = reference", map_start)
        start = terminal.send(b"f")
        terminal.wait(b"FOLLOWING", start)
        terminal.wait(b"[f] Following", start)
        active_mark = terminal.mark()
        assert "[f] Following" in active_mark[1], "active follow footer missing before pause"
        # Fixture snapshots 2-3 temporarily remove the aircraft position, then
        # resume. Observe both paused tokens as fresh output after active follow.
        terminal.wait_after(b"FOLLOWING PAUSED", active_mark)
        terminal.wait_after(b"[f] Paused", active_mark)
        paused_mark = terminal.mark()
        assert "[f] Following" in active_mark[1], "resume token missing from earlier active screen"
        assert "[f] Following" not in paused_mark[1], "paused screen still showed active follow footer"
        assert "[f] Paused" in paused_mark[1], "paused screen missing paused follow footer"
        assert "FOLLOWING" in paused_mark[1], "paused screen missing FOLLOWING substring check"
        assert b"[f] Following" not in terminal.output[paused_mark[0]:], "stale token present after paused mark"
        # Resume waits require output produced after paused_mark (or a fresh
        # screen transition from the paused screen); earlier active output and
        # the paused FOLLOWING substring must not satisfy them.
        terminal.wait_after(b"FOLLOWING", paused_mark, forbidden=b"FOLLOWING PAUSED")
        resumed_mark = terminal.mark()
        assert resumed_mark[0] > paused_mark[0], "resume wait matched without fresh output"
        assert "FOLLOWING PAUSED" not in resumed_mark[1], "paused state persisted on resumed screen"
        terminal.wait_after(b"[f] Following", paused_mark, forbidden=b"FOLLOWING PAUSED")
        resumed_mark = terminal.mark()
        assert resumed_mark[0] > paused_mark[0], "resume footer matched without fresh output"
        assert "[f] Following" in resumed_mark[1] and "FOLLOWING PAUSED" not in resumed_mark[1]
        start = terminal.send(b"+")
        terminal.wait(b"MAP STATUS", start)
        start = terminal.send(b"?")
        terminal.wait(b"[f] Follow aircraft", start)
        terminal.wait(b"[m] Switch to Track view", start)
        if expect_no_color:
            assert not re.search(rb"\x1b\[[0-9;]*(?:38|48);", terminal.output[map_start:]), "NO_COLOR follow replay Map leaked color SGR"
        start = terminal.send(b"\x1b")
        terminal.wait(b"MAP STATUS", start)
        start = terminal.send(b"l")
        terminal.wait(b"[f] Follow", start)
        terminal.wait_absent(b"FOLLOWING", start)
        start = terminal.send(b"f")
        terminal.wait(b"FOLLOWING", start)
        terminal.wait(b"[f] Following", start)
        start = terminal.send(b"0")
        terminal.wait(b"[f] Follow", start)
        terminal.wait_absent(b"FOLLOWING", start)
        terminal.finish(marker=b"CLI_TRACK_LIFECYCLE_OK")
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def track_map_resize_scenario(binary, name):
    terminal = Terminal(binary, "track-map-resize", sessions=1, test_name="TestTrackCLITerminalHelper")
    try:
        terminal.wait(b"AEROLATCH / TRACK")
        terminal.queries_allowed = False
        terminal.wait(b"TEST123")
        start = terminal.send(b"m")
        terminal.wait(b"MAP STATUS", start)
        terminal.resize(38, 12)
        terminal.wait(b"[m] Track")
        terminal.wait(b"[?] Help")
        terminal.send(b"l")
        terminal.resize(60, 18)
        terminal.wait(b"ALT 8,000 ft")
        terminal.resize(120, 32)
        terminal.wait(b"MAP STATUS")
        terminal.wait(b"Scale ")
        terminal.resize(30, 10)
        terminal.wait(b"Resize terminal to at least 38")
        terminal.resize(110, 32)
        terminal.wait(b"MAP STATUS")
        terminal.wait(b"TEST123")
        terminal.send(b"0")
        terminal.finish(marker=b"CLI_TRACK_MAP_OK")
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def nearby_web_scenario(binary, name):
    terminal = Terminal(binary, "nearby-cli-web", sessions=2, test_name="TestNearbyCLITerminalHelper")
    try:
        terminal.wait(b"CHOOSE LOCATION")
        terminal.queries_allowed = False
        start = terminal.send(b"j\r")
        terminal.wait(b"AEROLATCH / NEARBY", start)
        terminal.wait(b"TEST123", start)
        start = terminal.send(b"\r")
        terminal.wait(b"AEROLATCH / TRACK", start)
        terminal.wait(b"TEST123", start)
        terminal.wait(b"ARN", start)
        start = terminal.send(b"w")
        terminal.wait(b"Web view: http://127.0.0.1", start)
        start = terminal.send(b"\x1b")
        terminal.wait(b"AEROLATCH / NEARBY", start)
        terminal.wait(b"TEST123", start)
        start = terminal.send(b"\r")
        terminal.wait(b"AEROLATCH / TRACK", start)
        terminal.wait(b"TEST123", start)
        terminal.wait(b"ARN", start)
        start = terminal.send(b"w")
        terminal.wait(b"Web view: http://127.0.0.1", start)
        terminal.finish(marker=b"CLI_NEARBY_WEB_OK")
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def nearby_record_scenario(binary, name):
    terminal = Terminal(binary, "nearby-cli-record", sessions=2)
    try:
        terminal.wait(b"CHOOSE LOCATION")
        terminal.queries_allowed = False
        start = terminal.send(b"j\r")
        terminal.wait(b"AEROLATCH / NEARBY", start)
        terminal.wait(b"TEST123", start)
        # List r must not start recording; only nearby detail owns a track controller.
        terminal.send(b"r")
        start = terminal.send(b"\r")
        terminal.wait(b"AEROLATCH / TRACK", start)
        terminal.wait(b"TEST123", start)
        terminal.wait(b"ARN", start)
        terminal.wait(b"ROUGH TOUCHDOWN", start)
        start = terminal.send(b"r")
        terminal.wait(b"REC abc001.ndjson", start)
        start = terminal.send(b"\x1b")
        terminal.wait(b"AEROLATCH / NEARBY", start)
        terminal.wait(b"TEST123", start)
        terminal.finish(marker=b"CLI_NEARBY_RECORD_OK")
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def replay_scenario(binary, name):
    terminal = Terminal(binary, "nearby-replay", sessions=1)
    try:
        terminal.wait(b"AEROLATCH / NEARBY")
        terminal.queries_allowed = False
        terminal.wait(b"REPLAY1")
        terminal.wait(b"REPLAY2")
        assert not terminal.ever_displayed(b"CLOCK SKEW"), "compressed nearby playback produced a false clock-skew state"
        terminal.send(b"r")
        terminal.finish()
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def theme_scenario(binary, name, extra_env, expect_canvas, quit_key=b"q"):
    terminal = Terminal(binary, "nearby-replay", sessions=1, extra_env=extra_env)
    try:
        terminal.wait(b"AEROLATCH / NEARBY")
        terminal.queries_allowed = False
        terminal.wait(b"REPLAY1")
        if expect_canvas:
            assert re.search(rb"\x1b\[[0-9;]*48;", terminal.output), "explicit theme did not emit canvas background"
        else:
            assert not re.search(rb"\x1b\[[0-9;]*(?:38|48);", terminal.output), "NO_COLOR output leaked color/background SGR"
        terminal.finish(keys=quit_key)
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def nearby_theme_scenario(binary, name):
    terminal = Terminal(binary, "nearby-cli-theme", cycles=1, sessions=2, extra_env={"COLORFGBG": "0;15"})
    try:
        terminal.wait(b"CHOOSE LOCATION")
        terminal.queries_allowed = False
        assert re.search(rb"\x1b\[[0-9;]*48;", terminal.output), "place picker lacked explicit canvas"
        start = terminal.send(b"j\r")
        terminal.wait(b"AEROLATCH / NEARBY", start)
        terminal.wait(b"TEST123", start)
        assert re.search(rb"\x1b\[[0-9;]*48;", terminal.output[start:]), "nearby list lacked explicit canvas"
        start = terminal.send(b"\r")
        terminal.wait(b"AEROLATCH / TRACK", start)
        terminal.wait(b"TEST123", start)
        terminal.wait(b"ARN", start)
        assert re.search(rb"\x1b\[[0-9;]*48;", terminal.output[start:]), "detail lacked explicit canvas"
        start = terminal.send(b"\x1b")
        terminal.wait(b"AEROLATCH / NEARBY", start)
        terminal.wait(b"TEST123", start)
        assert re.search(rb"\x1b\[[0-9;]*48;", terminal.output[start:]), "returned nearby lacked explicit canvas"
        terminal.resize(30, 12)
        terminal.wait(b"Resize terminal to at least 38")
        terminal.resize(110, 32)
        terminal.wait(b"AEROLATCH / NEARBY")
        terminal.wait(b"TEST123")
        terminal.finish()
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def track_theme_scenario(binary, name):
    terminal = Terminal(binary, "track-theme", sessions=1, test_name="TestTrackCLITerminalHelper", extra_env={"COLORFGBG": "0;15"})
    try:
        terminal.wait(b"AEROLATCH / TRACK")
        terminal.queries_allowed = False
        terminal.wait(b"TEST123")
        assert re.search(rb"\x1b\[[0-9;]*48;", terminal.output), "track live lacked explicit canvas"
        terminal.resize(30, 12)
        terminal.wait(b"Resize terminal to at least 38")
        terminal.resize(110, 32)
        terminal.wait(b"AEROLATCH / TRACK")
        terminal.wait(b"TEST123")
        terminal.finish(marker=b"CLI_TRACK_THEME_OK")
        print(f"PASS foreground PTY: {name}")
    finally:
        terminal.close()


def write_test_config(root, theme=None, extra=None):
    if theme is None:
        return
    data = {"theme": theme}
    if extra:
        data.update(extra)
    with open(os.path.join(root, "config.json"), "w", encoding="utf-8") as handle:
        json.dump(data, handle)


def wait_config_theme(path, theme):
    deadline = time.monotonic() + 2
    last = None
    while time.monotonic() < deadline:
        try:
            with open(path, encoding="utf-8") as handle:
                data = json.load(handle)
            last = data
            if data.get("theme") == theme:
                return data
        except (OSError, ValueError) as error:
            last = error
        time.sleep(0.02)
    raise AssertionError(f"config theme did not become {theme!r}: {last!r}")


def track_picker_scenario(binary, name):
    with tempfile.TemporaryDirectory(prefix="aerolatch-track-picker-") as root:
        config_path = os.path.join(root, "config.json")
        write_test_config(root, "nord", {"keep": "yes"})
        terminal = Terminal(binary, "track-picker", sessions=1, test_name="TestTrackCLITerminalHelper",
                            extra_env={"AEROLATCH_TEST_CONFIG_ROOT": root})
        try:
            terminal.wait(b"AEROLATCH / TRACK")
            terminal.queries_allowed = False
            terminal.wait(b"TEST123")
            frame = terminal.screen.text().split("\n")
            cols = terminal.screen.cols
            assert frame[0].lstrip().startswith("AEROLATCH / TRACK"), f"track header missing: {frame[0]!r}"
            assert len(frame[0]) == cols - 1 and frame[0].endswith("● LIVE"), f"track badge alignment changed: {frame[0]!r}"
            assert frame[-1].lstrip().startswith("[r] Record") and frame[-1].endswith("[q] Quit"), f"track keys not anchored: {frame[-1]!r}"
            assert frame[-2].lstrip().startswith("https://www.adsb.lol"), f"track attribution not anchored: {frame[-2]!r}"
            start = terminal.send(b"T")
            terminal.wait(b"THEME PICKER", start)
            terminal.wait(b"Applied: Nord", start)
            terminal.wait(b"Preview: Nord (same)", start)
            terminal.wait(b"[Enter] Apply & Save", start)
            start = terminal.send(b"k")
            terminal.wait(b"Preview: Tokyo Night", start)
            screen = terminal.screen.text()
            assert "▁" in screen and "▂" in screen, f"theme picker preview lacks sparklines: {screen!r}"
            assert all(line.strip() != "preview" for line in screen.splitlines()), "repeated preview metric caption"
            start = len(terminal.output)
            terminal.resize(60, 18)
            terminal.wait(b"[Enter] Save", start)
            compact_screen = terminal.screen.text()
            assert "Apply & Save" not in compact_screen, f"compact picker key hint kept wide wording: {compact_screen!r}"
            assert "[Esc] Cancel" in compact_screen and "[q] Quit" in compact_screen, f"compact picker missing actions: {compact_screen!r}"
            start = len(terminal.output)
            terminal.resize(38, 12)
            terminal.wait(b"[Enter] Save", start)
            minimum_screen = terminal.screen.text()
            for wanted in ("[↑↓] Preview", "[Enter] Save", "[Esc] Cancel", "[q] Quit"):
                assert wanted in minimum_screen, f"minimum picker missing {wanted!r}: {minimum_screen!r}"
            minimum_lines = minimum_screen.split("\n")
            assert minimum_lines[-1].strip() == "[Esc] Cancel   [q] Quit", f"minimum picker footer row changed: {minimum_lines[-3:]!r}"
            assert minimum_lines[-2].strip() == "[↑↓] Preview   [Enter] Save", f"minimum picker action row changed: {minimum_lines[-3:]!r}"
            assert "adsb.lol" in minimum_lines[-3].lower(), f"minimum picker attribution row changed: {minimum_lines[-3:]!r}"
            terminal.resize(110, 32)
            terminal.wait(b"[Enter] Apply & Save")
            start = terminal.send(b"\x1b")
            terminal.wait(b"RECENT EVENTS", start)
            with open(config_path, encoding="utf-8") as handle:
                assert json.load(handle) == {"theme": "nord", "keep": "yes"}, "Escape wrote config"
            start = terminal.send(b"T")
            terminal.wait(b"THEME PICKER", start)
            terminal.wait(b"Applied: Nord", start)
            start = terminal.send(b"jjjjj")
            terminal.wait(b"Preview: Dracula", start)
            start = terminal.send(b"\r")
            terminal.wait(b"RECENT EVENTS", start)
            data = wait_config_theme(config_path, "dracula")
            assert data.get("keep") == "yes", data
            terminal.finish(marker=b"CLI_TRACK_PICKER_OK")
            print(f"PASS foreground PTY: {name}")
        finally:
            terminal.close()


def track_picker_failure_scenario(binary, name):
    with tempfile.TemporaryDirectory(prefix="aerolatch-track-picker-fail-") as root:
        config_path = os.path.join(root, "config.json")
        malformed = b'{"theme":\n'
        with open(config_path, "wb") as handle:
            handle.write(malformed)
        terminal = Terminal(binary, "track-picker", sessions=1, test_name="TestTrackCLITerminalHelper",
                            extra_env={"AEROLATCH_TEST_CONFIG_ROOT": root})
        try:
            terminal.wait(b"AEROLATCH / TRACK")
            terminal.queries_allowed = False
            terminal.wait(b"TEST123")
            start = terminal.send(b"T")
            terminal.wait(b"THEME PICKER", start)
            terminal.wait(b"Applied: Auto", start)
            terminal.wait(b"Preview: Auto (same)", start)
            start = terminal.send(b"j")
            terminal.wait(b"Preview: Catppuccin Latte", start)
            start = terminal.send(b"\r")
            terminal.wait(b"read existing config:", start)
            terminal.wait(b"invalid JSON", start)
            terminal.wait(b"[Enter] Retry", start)
            terminal.wait(b"[Esc] Cancel", start)
            screen = terminal.screen.text()
            assert "Could not save config:" in screen or "Save failed:" in screen, f"save failure lacked clear error: {screen!r}"
            assert "Preview: Catppuccin Latte" in screen, "save failure lost preview"
            start = len(terminal.output)
            terminal.resize(38, 12)
            terminal.wait(b"[Enter] Retry", start)
            minimum_failure = terminal.screen.text()
            minimum_failure_lines = minimum_failure.split("\n")
            for wanted in ("Save failed:", "read existing config:", "Applied: Auto", "Preview: Catppuccin Latte", "[Enter] Retry", "[Esc] Cancel", "[q] Quit"):
                assert wanted in minimum_failure, f"38x12 save failure missing {wanted!r}: {minimum_failure!r}"
            assert minimum_failure_lines[-1].strip() == "[Esc] Cancel   [q] Quit", f"38x12 failure footer changed: {minimum_failure_lines[-3:]!r}"
            assert minimum_failure_lines[-2].strip() == "[↑↓] Preview   [Enter] Save", f"38x12 failure action rows changed: {minimum_failure_lines[-3:]!r}"
            assert any("[Enter] Retry" in line for line in minimum_failure_lines), (
                f"38x12 failure lost Retry row: {minimum_failure!r}"
            )
            assert not any("long-config-directory-segment-" in line for line in minimum_failure_lines), (
                f"38x12 failure leaked long path: {minimum_failure!r}"
            )
            start = len(terminal.output)
            terminal.resize(110, 32)
            terminal.wait(b"THEME PICKER", start)
            start = terminal.send(b"\x1b")
            terminal.wait(b"RECENT EVENTS", start)
            with open(config_path, "rb") as handle:
                assert handle.read() == malformed, "malformed config was overwritten"
            assert not [name for name in os.listdir(root) if name.startswith(".config-")], "temp config leaked"
            terminal.finish(marker=b"CLI_TRACK_PICKER_OK")
            print(f"PASS foreground PTY: {name}")
        finally:
            terminal.close()


def nearby_picker_scenario(binary, name):
    with tempfile.TemporaryDirectory(prefix="aerolatch-nearby-picker-") as root:
        config_path = os.path.join(root, "config.json")
        write_test_config(root, "nord")
        terminal = Terminal(binary, "nearby-cli-picker", cycles=1, sessions=2,
                            extra_env={"AEROLATCH_TEST_CONFIG_ROOT": root})
        try:
            terminal.wait(b"CHOOSE LOCATION")
            terminal.queries_allowed = False
            assert re.search(rb"\x1b\[[0-9;]*48;", terminal.output), "config-resolved place picker lacked explicit canvas"
            start = terminal.send(b"j\r")
            terminal.wait(b"AEROLATCH / NEARBY", start)
            terminal.wait(b"TEST123", start)
            frame = terminal.screen.text().split("\n")
            cols = terminal.screen.cols
            assert frame[0].lstrip().startswith("AEROLATCH / NEARBY"), f"nearby header missing: {frame[0]!r}"
            assert len(frame[0]) == cols - 1 and frame[0].endswith("FRESH"), f"nearby badge alignment changed: {frame[0]!r}"
            assert frame[-1].lstrip() == "[↑↓] Select   [Enter] Track   [T] Theme   [m] Map   [?] Help   [q] Quit", f"nearby keys not anchored: {frame[-1]!r}"
            assert frame[-2].lstrip().startswith("https://"), f"nearby attribution not anchored: {frame[-2]!r}"
            start = terminal.send(b"T")
            terminal.wait(b"THEME PICKER", start)
            terminal.wait(b"Applied: Nord", start)
            terminal.wait(b"Preview: Nord (same)", start)
            start = terminal.send(b"j")
            terminal.wait(b"Preview: Gruvbox Dark", start)
            start = terminal.send(b"\x1b")
            terminal.wait(b"AIRCRAFT / NEAREST FIRST", start)
            with open(config_path, encoding="utf-8") as handle:
                assert json.load(handle) == {"theme": "nord"}, "nearby Escape wrote config"
            start = terminal.send(b"T")
            terminal.wait(b"THEME PICKER", start)
            start = terminal.send(b"jjjjj")
            terminal.wait(b"Preview: Dracula", start)
            start = terminal.send(b"\r")
            terminal.wait(b"AIRCRAFT / NEAREST FIRST", start)
            wait_config_theme(config_path, "dracula")
            terminal.finish()
            print(f"PASS foreground PTY: {name}")
        finally:
            terminal.close()


def track_picker_nocolor_scenario(binary, name):
    with tempfile.TemporaryDirectory(prefix="aerolatch-track-picker-nocolor-") as root:
        write_test_config(root, "nord")
        terminal = Terminal(binary, "track-picker", sessions=1, test_name="TestTrackCLITerminalHelper",
                            extra_env={"AEROLATCH_TEST_CONFIG_ROOT": root, "NO_COLOR": "1"})
        try:
            terminal.wait(b"AEROLATCH / TRACK")
            terminal.queries_allowed = False
            terminal.wait(b"TEST123")
            start = terminal.send(b"T")
            terminal.wait(b"THEME PICKER", start)
            terminal.wait(b"Applied: Nord", start)
            assert not re.search(rb"\x1b\[[0-9;]*(?:38|48);", terminal.output), "NO_COLOR picker leaked color SGR"
            start = terminal.send(b"\x1b")
            terminal.wait(b"RECENT EVENTS", start)
            terminal.finish(marker=b"CLI_TRACK_PICKER_OK")
            print(f"PASS foreground PTY: {name}")
        finally:
            terminal.close()


CUSTOM_HARBOR_NIGHT_THEME = {
    "name": "Harbor Night",
    "extends": "tokyo-night",
    "colors": {"accent": "#94E2D5", "brand": "#89B4FA"},
}

CUSTOM_ROSE_PINE_DAWN_THEME = {
    "name": "Rosé Pine Dawn",
    "colors": {
        "canvas": "#FAF4ED",
        "surface": "#F2E9E1",
        "surfaceSelected": "#DDD7D6",
        "rule": "#CECACD",
        "ink": "#464261",
        "muted": "#6A6783",
        "subtle": "#8A8498",
        "accent": "#286983",
        "brand": "#785F94",
        "good": "#42717A",
        "warn": "#975D10",
        "bad": "#A44F67",
    },
}

ROSE_PINE_DAWN_NAME = "Rosé Pine Dawn"


def write_test_theme(root, name, data):
    theme_dir = os.path.join(root, "themes")
    os.makedirs(theme_dir, exist_ok=True)
    with open(os.path.join(theme_dir, name + ".json"), "w", encoding="utf-8") as handle:
        json.dump(data, handle, indent=2)


def track_custom_theme_scenario(binary, name):
    with tempfile.TemporaryDirectory(prefix="aerolatch-custom-theme-") as root:
        config_path = os.path.join(root, "config.json")
        write_test_config(root, "nord", {"keep": "yes", "unknown": {"nested": True}})
        write_test_theme(root, "harbor-night", CUSTOM_HARBOR_NIGHT_THEME)
        write_test_theme(root, "rose-pine-dawn", CUSTOM_ROSE_PINE_DAWN_THEME)
        env = {"AEROLATCH_TEST_CONFIG_ROOT": root, "COLORTERM": "truecolor"}
        expected_config = {"theme": "nord", "keep": "yes", "unknown": {"nested": True}}
        terminal = Terminal(binary, "track-picker", sessions=1, test_name="TestTrackCLITerminalHelper", extra_env=env)
        try:
            terminal.wait(b"AEROLATCH / TRACK")
            terminal.queries_allowed = False
            terminal.wait(b"TEST123")
            start = terminal.send(b"T")
            terminal.wait(b"THEME PICKER", start)
            terminal.wait(b"Applied: Nord", start)
            terminal.wait(b"Preview: Nord (same)", start)
            terminal.wait(b"Harbor Night", start)
            terminal.wait(ROSE_PINE_DAWN_NAME.encode("utf-8"), start)
            start = terminal.send(b"jjjjjj")
            terminal.wait(b"Preview: Harbor Night", start)
            screen = terminal.screen.text()
            assert "Applied: Nord" in screen and "Preview: Harbor Night" in screen, screen
            assert b"48;2;26;27;38" in terminal.output[start:], "inherited custom canvas was not previewed"
            assert b"148;226;213" in terminal.output[start:], "inherited custom accent was not previewed"
            start = terminal.send(b"j")
            terminal.wait(("Preview: " + ROSE_PINE_DAWN_NAME).encode("utf-8"), start)
            screen = terminal.screen.text()
            assert "Applied: Nord" in screen and f"Preview: {ROSE_PINE_DAWN_NAME}" in screen, screen
            assert b"48;2;250;244;237" in terminal.output[start:], "standalone custom canvas was not previewed"
            start = terminal.send(b"\x1b")
            terminal.wait(b"RECENT EVENTS", start)
            assert b"48;2;46;52;64" in terminal.output[start:], "Escape did not restore applied Nord canvas"
            with open(config_path, encoding="utf-8") as handle:
                assert json.load(handle) == expected_config, "Escape wrote config"
            start = terminal.send(b"T")
            terminal.wait(b"THEME PICKER", start)
            terminal.wait(b"Applied: Nord", start)
            start = terminal.send(b"jjjjjjj")
            terminal.wait(("Preview: " + ROSE_PINE_DAWN_NAME).encode("utf-8"), start)
            start = terminal.send(b"\r")
            terminal.wait(b"RECENT EVENTS", start)
            data = wait_config_theme(config_path, "rose-pine-dawn")
            assert data == {"theme": "rose-pine-dawn", "keep": "yes", "unknown": {"nested": True}}, data
            assert b"48;2;250;244;237" in terminal.output[start:], "standalone custom canvas not active after Enter"
            terminal.finish(marker=b"CLI_TRACK_PICKER_OK")
            print(f"PASS foreground PTY: {name} (persist)")
        finally:
            terminal.close()

        restarted = Terminal(binary, "track-picker", sessions=1, test_name="TestTrackCLITerminalHelper", extra_env=env)
        try:
            restarted.wait(b"AEROLATCH / TRACK")
            restarted.queries_allowed = False
            restarted.wait(b"TEST123")
            assert b"48;2;250;244;237" in restarted.output, "restart did not resolve saved standalone custom theme"
            start = restarted.send(b"T")
            restarted.wait(b"THEME PICKER", start)
            restarted.wait(("Applied: " + ROSE_PINE_DAWN_NAME).encode("utf-8"), start)
            restarted.wait(("Preview: " + ROSE_PINE_DAWN_NAME + " (same)").encode("utf-8"), start)
            restarted.wait(b"Harbor Night", start)
            restarted.wait(ROSE_PINE_DAWN_NAME.encode("utf-8"), start)
            start = restarted.send(b"\x1b")
            restarted.wait(b"RECENT EVENTS", start)
            restarted.finish(marker=b"CLI_TRACK_PICKER_OK")
            print(f"PASS foreground PTY: {name} (restart)")
        finally:
            restarted.close()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, help="compiled internal/cli test binary")
    args = parser.parse_args()
    binary = os.path.abspath(args.binary)
    scenario(binary, "repeated nearby/detail/back, identity and reference route", "nearby-cli", cycles=3)
    scenario(binary, "Esc during stalled telemetry and route requests", "nearby-cli-slow")
    scenario(binary, "q during stalled requests", "nearby-cli-slow", returns=False)
    scenario(binary, "Ctrl+C during stalled requests", "nearby-cli-slow", returns=False, quit_key=b"\x03")
    scenario(binary, "Esc/q during Retry-After cooldown", "nearby-cli-cooldown")
    scenario(binary, "SFT/ARN airport arrival after ADS-B loss; shared board cache", "nearby-cli-swedavia", cycles=2)
    scenario(binary, "Esc during a stalled authenticated airport request", "nearby-cli-swedavia-slow")
    scenario(binary, "exported key with explicit Swedavia opt-out", "nearby-cli-swedavia-off")
    nearby_map_scenario(binary, "nearby Map controls, selection, help, detail handoff and return")
    replay_map_scenario(binary, "recorded nearby replay Map controls and help")
    nearby_web_scenario(binary, "nearby detail w launches live web view, closes on Esc and gets a new session")
    nearby_record_scenario(binary, "nearby list and detail interactive recordings stay independent")
    replay_scenario(binary, "recorded nearby replay without network access")
    track_record_scenario(binary, "recorded track TUI closes cleanly on quit")
    track_interactive_record_scenario(binary, "track TUI r records, stops, and rejects overwrite")
    track_web_scenario(binary, "track TUI w launches live web view and closes server on quit")
    track_replay_scenario(binary, "recorded track replay renders final frame and exits without network access")
    track_map_live_scenario(binary, "Track Map live toggle, controls, help, recording, web and Track return")
    track_map_live_scenario(binary, "Track Map photo opt-in hides photo in Map mode", mode="track-map-photo", photo=True)
    track_map_return_record_web_scenario(binary, "Track detail Map recording, web, toggle and Esc return")
    track_map_replay_scenario(binary, "recorded Track Map replay controls and help")
    track_map_replay_scenario(binary, "Track Map explicit theme canvas and picker in replay", extra_env={"AEROLATCH_THEME": "dracula"}, expect_canvas=True)
    track_map_replay_scenario(binary, "Track Map NO_COLOR replay has no color SGR leaks", extra_env={"AEROLATCH_THEME": "dracula", "NO_COLOR": "1"}, expect_no_color=True)
    track_map_follow_replay_scenario(binary, "recorded Track Map follow pause/resume, zoom, pan, reset and Help")
    track_map_follow_replay_scenario(binary, "recorded Track Map follow NO_COLOR has no color SGR leaks", extra_env={"AEROLATCH_THEME": "dracula", "NO_COLOR": "1"}, expect_no_color=True)
    track_map_resize_scenario(binary, "Track Map responsive resize across compact, wide and minimum sizes")
    theme_scenario(binary, "explicit dracula nearby replay canvas", {"AEROLATCH_THEME": "dracula"}, True)
    theme_scenario(binary, "explicit nord theme Ctrl+C restores terminal", {"AEROLATCH_THEME": "nord"}, True, quit_key=b"\x03")
    theme_scenario(binary, "NO_COLOR explicit theme has no SGR leaks", {"AEROLATCH_THEME": "dracula", "NO_COLOR": "1"}, False)
    nearby_theme_scenario(binary, "explicit nearby CLI picker/list/detail/back canvas and resize")
    track_theme_scenario(binary, "explicit track live canvas and resize prompt")
    track_picker_scenario(binary, "theme picker applied/preview, Escape restore, Enter persistence and config preservation")
    track_picker_failure_scenario(binary, "theme picker save failure keeps preview/error and protects malformed config")
    nearby_picker_scenario(binary, "nearby theme picker preview, Escape restore and Enter persistence")
    track_picker_nocolor_scenario(binary, "NO_COLOR theme picker remains usable without color SGR")
    track_custom_theme_scenario(binary, "custom inherited/standalone themes preview, Escape restore, persistence and restart")


if __name__ == "__main__":
    main()
