"""Phase C: cases that need Tesseract, plus the launcher window's server driven over its own API."""
import ctypes
import http.client
import json
import os
import re
import shutil
import subprocess
import time
from ctypes import wintypes

from common import *  # noqa: F403


def limited_run(args, limit_mb, timeout=900):
    """Run under a job object that caps the committed memory of the whole process tree."""
    k = ctypes.windll.kernel32
    k.CreateJobObjectW.restype = wintypes.HANDLE

    class BASIC(ctypes.Structure):
        _fields_ = [("a", ctypes.c_int64), ("b", ctypes.c_int64), ("LimitFlags", wintypes.DWORD),
                    ("c", ctypes.c_size_t), ("d", ctypes.c_size_t), ("e", wintypes.DWORD), ("f", ctypes.c_size_t),
                    ("g", wintypes.DWORD), ("h", wintypes.DWORD)]

    class EXT(ctypes.Structure):
        _fields_ = [("Basic", BASIC), ("io", ctypes.c_uint64 * 6), ("ProcessMemoryLimit", ctypes.c_size_t),
                    ("JobMemoryLimit", ctypes.c_size_t), ("p1", ctypes.c_size_t), ("p2", ctypes.c_size_t)]

    job = k.CreateJobObjectW(None, None)
    info = EXT()
    info.Basic.LimitFlags = 0x200 | 0x2000
    info.JobMemoryLimit = limit_mb * 1048576
    k.SetInformationJobObject(wintypes.HANDLE(job), 9, ctypes.byref(info), ctypes.sizeof(info))
    t0 = time.time()
    p = start(args)
    assigned = k.AssignProcessToJobObject(wintypes.HANDLE(job), wintypes.HANDLE(int(p._handle)))
    r = finish(p, t0, args, timeout)
    r["jobAssigned"] = bool(assigned)
    r["limitMB"] = limit_mb
    r["err"] = r["err"][:600] + (" .. " + r["err"][-300:] if len(r["err"]) > 900 else "")
    k.CloseHandle(wintypes.HANDLE(job))
    return r


def e16():
    d = fresh("e16")
    c = cbz(os.path.join(d, "comic.cbz"), 6, w=2000, h=3000, noise=True)
    big = write(os.path.join(d, "huge.png"), png(9900, 9900))
    txt = big_text(os.path.join(d, "doc.txt"), 60)
    out = {}
    for name, src, limit in (("comic", c, 150), ("picture99MP", big, 200), ("text60MB", txt, 200)):
        od = os.path.join(d, "o_" + name)
        out[name] = {"run": limited_run(["convert", src, "--noopen", "--folder", od], limit),
                     "outputs": outputs(od) if os.path.exists(od) else None}
    od = os.path.join(d, "o_picture_free")
    out["picture99MP-unlimited"] = {"run": convert(big, "--folder", od, timeout=900),
                                    "outputs": outputs(od) if os.path.exists(od) else None}
    od = os.path.join(d, "o_picture_x86")
    out["picture99MP-x86"] = {"run": convert(big, "--folder", od, exe=EXE86, timeout=900),
                              "outputs": outputs(od) if os.path.exists(od) else None}
    shutil.rmtree(d, ignore_errors=True)
    return out


def big_comic(d, pages=40):
    return cbz(os.path.join(d, "long.cbz"), pages, w=1400, h=2000, noise=True)


def e21():
    d = fresh("e21")
    src = big_comic(d)
    od = os.path.join(d, "long")
    a = ["convert", src, "--noopen"]
    p = start(a)
    seen = []
    for _ in range(200):
        time.sleep(0.25)
        seen = procs("tesseract")
        if seen or p.poll() is not None:
            break
    alive = p.poll() is None
    p.kill()
    p.communicate()
    time.sleep(3)
    left = procs("tesseract")
    state = {"marker": marker(od), "lockLeft": os.path.exists(os.path.join(od, ".doc-html-translate.lock"))}
    again = convert(src, timeout=1200)
    return {"wasRunning": alive, "helpersBeforeKill": seen, "helpersAfterKill": left, "afterKill": state,
            "nextRun": again, "final": marker(od)}


def e27():
    d = fresh("e27")
    td = os.path.join(os.environ["LOCALAPPDATA"], "doc-html-translate", "tessdata")
    os.makedirs(td, exist_ok=True)
    src = write(os.path.join(d, "picture.png"), png(800, 400, True))
    good = run(["ocr", "download", "--lang", "fra"], timeout=300)
    p = os.path.join(td, "fra.traineddata")
    data = open(p, "rb").read() if os.path.exists(p) else b""
    out = {"download": good, "userPackBytes": len(data), "langDir": td}
    try:
        for label, content in (("truncated", data[:len(data) // 3]), ("zero", b"")):
            write(p, content)
            od = os.path.join(d, "o_" + label)
            r = convert(src, "--ocr-lang", "fra", "--folder", od)
            out[label] = {"run": r, "outputs": outputs(od) if os.path.exists(od) else None,
                          "list": run(["ocr", "langs"])["out"][-400:]}
    finally:
        if data:
            write(p, data)
    return out


class Gui:
    def __init__(self):
        e = dict(os.environ)
        e["DOCHT_GUI_NO_WINDOW"] = "1"
        self.p = subprocess.Popen([UI], env=e, cwd=BIN)
        self.port = None
        for _ in range(60):
            time.sleep(0.25)
            r = subprocess.run(["netstat", "-ano", "-p", "TCP"], capture_output=True).stdout.decode("utf-8", "replace")
            m = [l.split() for l in r.split("\n") if l.strip().endswith(" %d" % self.p.pid)]
            ports = [x[1] for x in m if x and x[1].startswith("127.0.0.1:")]
            if ports:
                self.port = int(ports[0].split(":")[1])
                break
        if not self.port:
            raise RuntimeError("no listening port; exit=%s" % self.p.poll())
        _, _, page = self.req("GET", "/", token=False)
        self.token = re.search(r'name="dht-token" content="([^"]+)"', page).group(1)

    def conn(self, timeout=600):
        return http.client.HTTPConnection("127.0.0.1", self.port, timeout=timeout)

    def req(self, method, path, body=None, token=True, timeout=600):
        c = self.conn(timeout)
        h = {}
        if token:
            h["X-DHT-Token"] = self.token
        if method == "POST":
            h["Content-Type"] = "application/json"
        c.request(method, path, json.dumps(body).encode() if body is not None else None, h)
        r = c.getresponse()
        data = r.read().decode("utf-8", "replace")
        hd = dict(r.getheaders())
        c.close()
        return r.status, hd, data

    def open_run(self, body):
        c = self.conn()
        c.request("POST", "/api/run", json.dumps(body).encode(),
                  {"X-DHT-Token": self.token, "Content-Type": "application/json"})
        return c, c.getresponse()

    def stop(self):
        self.p.kill()


def body(src, **kw):
    b = {"input": src, "output": "", "noTranslate": True, "noOpen": True, "splitSize": "5000", "singlePage": True}
    b.update(kw)
    return b


def settings_path():
    return os.path.join(os.environ["LOCALAPPDATA"], "doc-html-translate", "ui-settings.json")


def e26():
    d = fresh("e26")
    src = write(os.path.join(d, "doc.txt"), paragraphs(10))
    sp = settings_path()
    os.makedirs(os.path.dirname(sp), exist_ok=True)
    out = {}
    variants = (("garbage", b"\x00\xff{{not json"), ("truncated", b'{"lang":"ru","ocr":tr'),
                ("wrongTypes", json.dumps({"lang": 17, "ocr": "да", "splitSize": {"a": 1}, "recent": "x"}).encode()),
                ("empty", b""), ("readonly", b'{"lang":"uk"}'))
    try:
        for label, data in variants:
            subprocess.run(["attrib", "-r", sp], capture_output=True)
            write(sp, data)
            if label == "readonly":
                subprocess.run(["attrib", "+r", sp], capture_output=True)
            g = Gui()
            st, hd, got = g.req("GET", "/api/settings")
            post, _, ptext = g.req("POST", "/api/settings", {"lang": "en"})
            c, r = g.open_run(body(src, force=True))
            tail_ = r.read().decode("utf-8", "replace")[-200:]
            out[label] = {"get": st, "corruptHeader": hd.get("X-Settings-Corrupt"), "body": got[:200],
                          "save": post, "saveText": ptext[:200], "runTail": tail_}
            g.stop()
    finally:
        subprocess.run(["attrib", "-r", sp], capture_output=True)
        for f in os.listdir(os.path.dirname(sp)):
            if f.startswith("ui-settings"):
                os.remove(os.path.join(os.path.dirname(sp), f))
    return out


def e29():
    d = fresh("e29")
    src = big_comic(d, 14)
    g = Gui()
    out = {}
    try:
        c1, r1 = g.open_run(body(src))
        c2, r2 = g.open_run(body(src))
        out["second"] = {"status": r2.status, "text": r2.read().decode("utf-8", "replace")[:200]}
        time.sleep(2)
        st, _, txt = g.req("POST", "/api/cancel", {"input": src, "output": ""})
        out["cancel"] = {"status": st, "text": txt[:100]}
        c3, r3 = g.open_run(body(src))
        early = {"status": r3.status}
        data = r3.read().decode("utf-8", "replace")
        early["tail"] = data[-500:]
        out["restartAtOnce"] = early
        out["first"] = r1.read().decode("utf-8", "replace")[-300:]
        if r3.status != 200 or '"done"' not in data:
            time.sleep(8)
            c4, r4 = g.open_run(body(src))
            out["restartLater"] = {"status": r4.status, "tail": r4.read().decode("utf-8", "replace")[-300:]}
        od = os.path.join(d, "long")
        out["marker"] = marker(od)
        write(os.path.join(od, "my notes.txt"), "my own work")
        st, _, txt = g.req("POST", "/api/delete-output", {"input": src, "output": ""})
        out["deleteResult"] = {"status": st, "text": txt[:200], "folderExists": os.path.exists(od),
                               "userFileExists": os.path.exists(os.path.join(od, "my notes.txt"))}
    finally:
        g.stop()
    return out


def e30():
    d = fresh("e30")
    src = big_comic(d, 40)
    od = os.path.join(d, "long")
    g = Gui()
    try:
        c, r = g.open_run(body(src))
        seen = []
        for _ in range(100):
            time.sleep(0.25)
            seen = procs("tesseract")
            if seen:
                break
        during = procs("doc-html-translate", "tesseract")
        r.close()
        c.close()
        time.sleep(15)
        after = procs("doc-html-translate", "tesseract")
        return {"during": during, "after": after, "marker": marker(od), "guiAlive": g.p.poll() is None,
                "lockLeft": os.path.exists(os.path.join(od, ".doc-html-translate.lock"))}
    finally:
        g.stop()



def vhd_script(lines):
    s = write(os.path.join(WORK, "dp.txt"), "\n".join(lines) + "\n")
    return subprocess.run(["diskpart", "/s", s], capture_output=True).returncode


def vhd(name, mb, letter):
    p = os.path.join(WORK, name + ".vhdx")
    if os.path.exists(p):
        vhd_script(['select vdisk file="%s"' % p, "detach vdisk"])
        os.remove(p)
    code = vhd_script(['create vdisk file="%s" maximum=%d type=fixed' % (p, mb), "attach vdisk",
                       "create partition primary", "format fs=ntfs quick label=%s" % name, "assign letter=%s" % letter])
    time.sleep(3)
    return p, code, letter + ":\\"


def e24():
    d = fresh("e24s")
    p, code, root = vhd("SZAUSB2", 600, "U")
    out = {"diskpart": code}
    try:
        src = cbz(root + "comic.cbz", 90, w=1200, h=1600, noise=True)
        od = os.path.join(d, "out")
        a = ["convert", src, "--noopen", "--folder", od]
        t0 = time.time()
        proc = start(a)
        first = os.path.join(od, "comic", "page_003.png")
        for _ in range(4000):
            if os.path.exists(first) or proc.poll() is not None:
                break
            time.sleep(0.002)
        ntdll = ctypes.windll.ntdll
        ntdll.NtSuspendProcess(wintypes.HANDLE(int(proc._handle)))
        out["suspendedRunning"] = proc.poll() is None
        out["pagesAtPull"] = len([f for f in os.listdir(os.path.join(od, "comic")) if f.endswith(".png")])
        vhd_script(['select vdisk file="%s"' % p, "detach vdisk"])
        out["driveGone"] = not os.path.exists(src)
        ntdll.NtResumeProcess(wintypes.HANDLE(int(proc._handle)))
        r = finish(proc, t0, a, 300)
        r["skippedWarnings"] = r["out"].count("skipped:")
        out["run"] = r
        out["outputs"] = outputs(od) if os.path.exists(od) else None
    finally:
        vhd_script(['select vdisk file="%s"' % p, "detach vdisk"])
        if os.path.exists(p):
            os.remove(p)
    return out


def e15ocr():
    d = fresh("e15o")
    src = write(os.path.join(d, "Картинка.png"), png(1600, 1200, True))
    p, code, root = vhd("SZATEMP2", 16, "W")
    out = {"diskpart": code}
    try:
        tmp = root + "tmp"
        os.makedirs(tmp)
        for name, size in (("filler", 65536), ("filler2", 512)):
            try:
                with open(root + name, "wb") as f:
                    while True:
                        f.write(b"\x00" * size)
                        f.flush()
            except OSError:
                pass
        od = os.path.join(d, "o")
        out["run"] = convert(src, "--folder", od, env={"TEMP": tmp, "TMP": tmp})
        out["outputs"] = outputs(od) if os.path.exists(od) else None
    finally:
        vhd_script(['select vdisk file="%s"' % p, "detach vdisk"])
        if os.path.exists(p):
            os.remove(p)
    return out


main("c", [("E15o", e15ocr), ("E24", e24), ("E16", e16), ("E21", e21), ("E27", e27), ("E26", e26), ("E29", e29), ("E30", e30)])
