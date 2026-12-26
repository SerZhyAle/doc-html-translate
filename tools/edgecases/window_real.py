"""The three checks that need the real window or the real browser: E04 opening, E26 read-only, E30 window close.

Runs in the signed-in session of a stage machine, with the same layout as the other phases (see common.py).
E30 needs Tesseract installed, so that a helper process exists to be left behind.
"""
import base64
import ctypes
import os
import subprocess
import time
import urllib.parse
from ctypes import wintypes

from common import *  # noqa: F403

user32 = ctypes.windll.user32
WM_CLOSE = 0x0010


def windows(prefix):
    """Visible browser windows whose title starts with prefix."""
    found = []
    proto = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND, wintypes.LPARAM)

    def visit(h, _):
        if user32.IsWindowVisible(h):
            title = ctypes.create_unicode_buffer(400)
            kind = ctypes.create_unicode_buffer(100)
            user32.GetWindowTextW(h, title, 400)
            user32.GetClassNameW(h, kind, 100)
            if kind.value.startswith("Chrome_WidgetWin") and title.value.startswith(prefix):
                found.append((h, title.value))
        return True

    user32.EnumWindows(proto(visit), 0)
    return found


def wait_window(prefix, seconds=60):
    for _ in range(seconds * 4):
        w = windows(prefix)
        if w:
            return w[0]
        time.sleep(0.25)
    return None


def close_windows(prefix):
    for h, _ in windows(prefix):
        user32.PostMessageW(h, WM_CLOSE, 0, 0)


def key(vk, up=False):
    user32.keybd_event(vk, 0, 2 if up else 0, 0)


def focus(h):
    key(0x12)
    user32.SetForegroundWindow(h)
    key(0x12, True)
    time.sleep(0.5)
    return user32.GetForegroundWindow() == h


def ctrl_enter(h):
    focused = focus(h)
    key(0x11)
    key(0x0D)
    key(0x0D, True)
    key(0x11, True)
    return focused


def close_stray_tabs():
    """Closes only a tab whose own title names this run's work folder, left by a conversion that opened it."""
    proto = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.HWND, wintypes.LPARAM)
    stray = []

    def visit(h, _):
        title = ctypes.create_unicode_buffer(600)
        user32.GetWindowTextW(h, title, 600)
        if user32.IsWindowVisible(h) and "SzaEdge/work" in title.value:
            stray.append(h)
        return True

    user32.EnumWindows(proto(visit), 0)
    for h in stray:
        if focus(h):
            key(0x11)
            key(0x57)
            key(0x57, True)
            key(0x11, True)
    return len(stray)


def screenshot(name, h):
    """The rectangle of one window only: the stage may hold other people's windows."""
    os.makedirs(OUT, exist_ok=True)
    path = os.path.join(OUT, name)
    rect = wintypes.RECT()
    user32.GetWindowRect(h, ctypes.byref(rect))
    script = ("Add-Type -AssemblyName System.Drawing; "
              "$i=New-Object System.Drawing.Bitmap %d,%d; "
              "[System.Drawing.Graphics]::FromImage($i).CopyFromScreen(%d,%d,0,0,$i.Size); "
              "$i.Save('%s')" % (rect.right - rect.left, rect.bottom - rect.top, rect.left, rect.top, path))
    encoded = base64.b64encode(script.encode("utf-16-le")).decode()
    subprocess.run(["powershell", "-NoProfile", "-EncodedCommand", encoded], capture_output=True)
    return os.path.exists(path)


def settings_dir():
    return os.path.join(os.environ["LOCALAPPDATA"], "doc-html-translate")


def clear_settings():
    d = settings_dir()
    os.makedirs(d, exist_ok=True)
    for f in os.listdir(d):
        if f.startswith("ui-settings"):
            p = os.path.join(d, f)
            subprocess.run(["attrib", "-r", p], capture_output=True)
            os.remove(p)


def stop_ui():
    subprocess.run(["taskkill", "/" + "f", "/im", "doc-html-ui.exe"], capture_output=True)
    close_windows("DOC-HTML-UI")
    time.sleep(2)


BROWSERS = {
    "chrome": r"C:\Program Files\Google\Chrome\Application\chrome.exe",
    "edge": r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe",
}


def index_of(d):
    for base, _, files in os.walk("\\\\?\\" + d):
        if "index.html" in files:
            return os.path.join(base, "index.html")[4:]
    return None


def renders(path, profile):
    """What a headless browser with its own empty profile gets from a local page."""
    url = "file:///" + urllib.parse.quote(path.replace("\\", "/"), safe="/:")
    out = {"pathLength": len(path)}
    for name, exe in BROWSERS.items():
        if not os.path.exists(exe):
            continue
        r = subprocess.run([exe, "--headless=new", "--disable-gpu", "--no-first-run", "--dump-dom",
                            "--user-data-dir=" + os.path.join(profile, name), url],
                           capture_output=True, timeout=90)
        dom = r.stdout.decode("utf-8", "replace")
        out[name] = {"bookText": "Абзац 1." in dom, "notFound": "ERR_FILE_NOT_FOUND" in dom}
    return out


def e04():
    d = fresh("e04w")
    deep = d
    while len(deep) < 300:
        deep = os.path.join(deep, "очень длинная папка с книгами")
    os.makedirs("\\\\?\\" + deep, exist_ok=True)
    name = "LongPathBook"
    write("\\\\?\\" + os.path.join(deep, name + ".txt"), paragraphs(100))
    src = os.path.join(deep, name + ".txt")
    r = run(["convert", src, "--noopen"], timeout=300)
    control = write(os.path.join(d, "short", name + ".txt"), paragraphs(100))
    convert(control)
    long_page, short_page = index_of(deep), index_of(os.path.join(d, "short"))
    profile = os.path.join(d, "profile")
    return {"sourceLength": len(src), "run": r, "strayTabsClosed": close_stray_tabs(),
            "long": renders(long_page, profile) if long_page else None,
            "short": renders(short_page, profile) if short_page else None}


def e26():
    clear_settings()
    sp = os.path.join(settings_dir(), "ui-settings.json")
    write(sp, b'{"lang":"en"}')
    subprocess.run(["attrib", "+r", sp], capture_output=True)
    out = {}
    try:
        subprocess.Popen([UI], cwd=BIN)
        w = wait_window("DOC-HTML-UI")
        if not w:
            return {"window": False}
        time.sleep(5)
        h = w[0]
        focus(h)
        user32.SetWindowPos(h, 0, 80, 60, 900, 640, 0x0004)
        time.sleep(4)
        out = {"window": True, "screenshot": screenshot("e26-readonly.png", h),
               "fileAfter": open(sp, encoding="utf-8", errors="replace").read()[:200]}
        close_windows("DOC-HTML-UI")
        time.sleep(3)
        out["fileAfterClose"] = open(sp, encoding="utf-8", errors="replace").read()[:200]
    finally:
        stop_ui()
        clear_settings()
    return out


def e30():
    d = fresh("e30w")
    src = cbz(os.path.join(d, "long.cbz"), 40, w=1400, h=2000, noise=True)
    od = os.path.join(d, "long")
    clear_settings()
    names = ("doc-html-translate", "tesseract")
    try:
        ui = subprocess.Popen([UI, src], cwd=BIN)
        w = wait_window("DOC-HTML-UI")
        if not w:
            return {"window": False}
        time.sleep(5)
        focused = ctrl_enter(w[0])
        seen = []
        for _ in range(360):
            time.sleep(0.25)
            seen = procs("tesseract")
            if seen:
                break
        during = procs(*names)
        shot = screenshot("e30-running.png", w[0])
        t0 = time.time()
        user32.PostMessageW(w[0], WM_CLOSE, 0, 0)
        left = during
        gone_after = None
        while time.time() - t0 < 60:
            time.sleep(0.5)
            left = procs(*names)
            if not left:
                gone_after = round(time.time() - t0, 1)
                break
        out = {"window": True, "focused": focused, "helperSeen": seen, "during": during, "screenshot": shot,
               "windowGone": not windows("DOC-HTML-UI"), "after": left, "childrenGoneAfterSec": gone_after,
               "marker": marker(od), "lockLeft": os.path.exists(os.path.join(od, ".doc-html-translate.lock"))}
        try:
            ui.wait(timeout=180)
            out["serverExitAfterSec"] = round(time.time() - t0, 1)
        except subprocess.TimeoutExpired:
            out["serverExitAfterSec"] = None
        out["nextRun"] = convert(src, timeout=1200)
        out["final"] = marker(od)
    finally:
        stop_ui()
        clear_settings()
    return out


main("w", [("E04", e04), ("E26", e26), ("E30", e30)])
