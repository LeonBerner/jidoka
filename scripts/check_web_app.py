"""Checks that a tsune binary serves the real web app, and not the page that says how to build it.

    python3 scripts/check_web_app.py bin/tsune

It starts a control plane in a new folder, loads the page, and loads each script and style that the page
names. The binary must run on this machine.
"""

import pathlib
import re
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

START_SECONDS = 30


def read(url):
    with urllib.request.urlopen(url, timeout=5) as response:
        return response.read().decode()


def wait_for(url, process):
    deadline = time.monotonic() + START_SECONDS
    while True:
        try:
            return read(url)
        except (urllib.error.URLError, ConnectionError, TimeoutError) as error:
            if process.poll() is not None or time.monotonic() > deadline:
                raise SystemExit(f"the control plane did not start: {error}")
            time.sleep(0.2)


def check_page(base, page):
    """Returns what is wrong with the web app at base, or None."""
    if '<div id="root">' not in page:
        return "the binary serves the placeholder page: build it with -tags webapp"
    assets = re.findall(r'(?:src|href)="(/assets/[^"]+\.(?:js|css))"', page)
    if {pathlib.Path(asset).suffix for asset in assets} != {".js", ".css"}:
        return f"the page names no script or no style: {assets}"
    for asset in assets:
        try:
            if not read(base + asset):
                return f"{asset} is empty"
        except urllib.error.HTTPError as error:
            return f"{asset} answers {error.code}"
    return None


def check(binary):
    with tempfile.TemporaryDirectory() as directory:
        subprocess.run([binary, "init", "--handle", "tsune-bot", directory], check=True, stdout=subprocess.DEVNULL)
        with socket.socket() as probe:
            probe.bind(("127.0.0.1", 0))
            address = f"127.0.0.1:{probe.getsockname()[1]}"
        config = pathlib.Path(directory, "config.yaml")
        text = config.read_text(encoding="utf-8")
        config.write_text(text.replace("listen: 127.0.0.1:7331", f"listen: {address}"), encoding="utf-8")
        with open(pathlib.Path(directory, "start.log"), "w+", encoding="utf-8") as log:
            process = subprocess.Popen([binary, "start", "--config", config], cwd=directory, stdout=log, stderr=log)
            try:
                return check_page(f"http://{address}", wait_for(f"http://{address}/", process))
            except SystemExit:
                log.seek(0)
                print(log.read(), file=sys.stderr)
                raise
            finally:
                process.terminate()
                process.wait(timeout=30)


def main():
    if len(sys.argv) != 2:
        raise SystemExit("usage: check_web_app.py <tsune binary>")
    binary = str(pathlib.Path(sys.argv[1]).resolve())
    if problem := check(binary):
        raise SystemExit(f"{binary}: {problem}")
    print(f"{binary} serves the web app")


if __name__ == "__main__":
    main()
