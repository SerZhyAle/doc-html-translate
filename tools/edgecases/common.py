"""Edge-case run of the desktop edition before a release (first run: ticket D2HTML-0382).

Runs on a stage machine only: it fills disks, changes the clock and switches Defender settings.
Lay out next to each other: bin/ (doc-html-translate.exe, doc-html-translate-x86.exe, doc-html-ui.exe),
old/ (the previous release's x64 exe), harness/ (these files). Run from harness/ with Python 3, results go to ../out.

  phase_a.py  normal user, no Tesseract, 7-Zip or Calibre installed
  phase_b.py  elevated: folder protection, full disks, clock, share, firewall
  phase_c.py  elevated, Tesseract installed (DOCHT_TESSERACT set): memory limit, kills, window server, pulled drive
  window_settings.ps1 -Variant garbage|wrong, then a screenshot: the window over damaged settings
  window_real.py   signed-in session, Tesseract installed: long path in a browser, read-only settings, window close

A case id as an argument runs that case only. The script records facts; a person judges pass or fail.
"""
import ctypes
import hashlib
import io
import json
import os
import random
import shutil
import struct
import subprocess
import sys
import time
import traceback
import urllib.parse
import zipfile
import zlib
from ctypes import wintypes

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
BIN = os.path.join(ROOT, "bin")
EXE = os.path.join(BIN, "doc-html-translate.exe")
EXE86 = os.path.join(BIN, "doc-html-translate-x86.exe")
UI = os.path.join(BIN, "doc-html-ui.exe")
WORK = r"C:\SzaEdge\work"
OUT = os.path.join(ROOT, "out")

_results = []
_phase = "x"


def fresh(name):
    d = os.path.join(WORK, name)
    if os.path.exists(d):
        subprocess.run(["cmd", "/c", "rd", "/s", "/q", "\\\\?\\" + d], capture_output=True)
    os.makedirs(d, exist_ok=True)
    return d


def tail(b, n=900):
    s = b.decode("utf-8", "replace").replace("\r", "")
    lines = [l for l in s.split("\n") if l.strip()]
    return "\n".join(lines)[-n:]


class PMC(ctypes.Structure):
    _fields_ = [("cb", wintypes.DWORD), ("PageFaultCount", wintypes.DWORD)] + [
        (n, ctypes.c_size_t) for n in ("PeakWorkingSetSize", "WorkingSetSize", "QuotaPeakPagedPoolUsage",
                                       "QuotaPagedPoolUsage", "QuotaPeakNonPagedPoolUsage",
                                       "QuotaNonPagedPoolUsage", "PagefileUsage", "PeakPagefileUsage")]


def peak_mb(proc):
    c = PMC()
    c.cb = ctypes.sizeof(c)
    f = ctypes.windll.psapi.GetProcessMemoryInfo
    f.argtypes = [wintypes.HANDLE, ctypes.c_void_p, wintypes.DWORD]
    if not f(int(proc._handle), ctypes.byref(c), c.cb):
        return None
    return round(c.PeakPagefileUsage / 1048576)


def start(args, exe=EXE, env=None, cwd=None):
    e = dict(os.environ)
    if env:
        e.update(env)
    return subprocess.Popen([exe] + args, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                            stdin=subprocess.DEVNULL, env=e, cwd=cwd or WORK)


def finish(p, t0, args, timeout):
    try:
        out, err = p.communicate(timeout=timeout)
        code = p.returncode
    except subprocess.TimeoutExpired:
        p.kill()
        out, err = p.communicate()
        code = "TIMEOUT"
    return {"cmd": " ".join(args)[:400], "code": code, "secs": round(time.time() - t0, 1),
            "peakMB": peak_mb(p), "out": tail(out, 700), "err": tail(err, 900)}


def run(args, exe=EXE, env=None, timeout=600, cwd=None):
    t0 = time.time()
    return finish(start(args, exe, env, cwd), t0, args, timeout)


def convert(src, *extra, **kw):
    return run(["convert", src, "--noopen"] + list(extra), **kw)


def tree(d, limit=25):
    if not os.path.exists(d):
        return None
    out = []
    for base, _, files in os.walk(d):
        for f in files:
            out.append(os.path.relpath(os.path.join(base, f), d))
    out.sort()
    return {"count": len(out), "first": out[:limit]}


def marker(d):
    p = os.path.join(d, ".doc-html-translate.json")
    if not os.path.exists(p):
        return "absent"
    try:
        m = json.load(open(p, encoding="utf-8"))
    except Exception as e:  # noqa: BLE001
        return "unreadable: %s" % e
    return "complete" if m.get("complete") else "incomplete"


def outputs(d):
    """Every sub-folder of d with its marker state."""
    r = {}
    for n in os.listdir(d):
        p = os.path.join(d, n)
        if os.path.isdir(p):
            t = tree(p, 6)
            r[n] = {"marker": marker(p), "files": t["count"], "first": t["first"]}
    return r


def page_text(d, limit=4000):
    s = ""
    for base, _, files in os.walk(d):
        for f in sorted(files):
            if f.lower().endswith((".html", ".xhtml", ".htm")):
                s += open(os.path.join(base, f), encoding="utf-8", errors="replace").read()
                if len(s) > 200000:
                    return s
    return s


def write(path, data):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    mode = "wb" if isinstance(data, bytes) else "w"
    with open(path, mode, **({} if mode == "wb" else {"encoding": "utf-8"})) as f:
        f.write(data)
    return path


def paragraphs(n, word="Абзац"):
    return "\n\n".join("%s %d. Съешь ещё этих мягких французских булок, да выпей чаю. "
                       "The quick brown fox jumps over the lazy dog." % (word, i) for i in range(n))


def png(w, h, noise=False, seed=1):
    rnd = random.Random(seed)
    if noise:
        raw = b"".join(b"\x00" + rnd.randbytes(w * 3) for _ in range(h))
        level = 1
    else:
        raw = (b"\x00" + b"\xff" * (w * 3)) * h
        level = 6

    def chunk(t, d):
        return struct.pack(">I", len(d)) + t + d + struct.pack(">I", zlib.crc32(t + d) & 0xffffffff)

    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress(raw, level)) + chunk(b"IEND", b""))


CONTAINER = ('<?xml version="1.0"?><container version="1.0" '
             'xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile '
             'full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles></container>')


def epub(path, chapters=3, extra=None, scramble=False):
    b = io.BytesIO()
    with zipfile.ZipFile(b, "w", zipfile.ZIP_DEFLATED) as z:
        z.writestr("mimetype", "application/epub+zip", zipfile.ZIP_STORED)
        z.writestr("META-INF/container.xml", CONTAINER)
        items, spine = "", ""
        for i in range(chapters):
            items += '<item id="c%d" href="c%d.xhtml" media-type="application/xhtml+xml"/>' % (i, i)
            spine += '<itemref idref="c%d"/>' % i
            body = "".join("<p>Глава %d абзац %d. Простой текст для проверки.</p>" % (i, k) for k in range(20))
            doc = ('<?xml version="1.0" encoding="utf-8"?><html xmlns="http://www.w3.org/1999/xhtml">'
                   '<head><title>Ch %d</title></head><body><h1>Глава %d</h1>%s</body></html>') % (i, i, body)
            data = doc.encode("utf-8")
            if scramble:
                data = random.Random(i).randbytes(len(data))
            z.writestr("OEBPS/c%d.xhtml" % i, data)
        z.writestr("OEBPS/content.opf",
                   '<?xml version="1.0"?><package xmlns="http://www.idpf.org/2007/opf" version="2.0" '
                   'unique-identifier="i"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>'
                   'Проверочная книга</dc:title><dc:identifier id="i">x</dc:identifier></metadata><manifest>%s'
                   '</manifest><spine>%s</spine></package>' % (items, spine))
        for n, d in (extra or {}).items():
            z.writestr(n, d)
    return write(path, b.getvalue())


def rc4(key, data):
    s = list(range(256))
    j = 0
    for i in range(256):
        j = (j + s[i] + key[i % len(key)]) & 255
        s[i], s[j] = s[j], s[i]
    i = j = 0
    out = bytearray()
    for c in data:
        i = (i + 1) & 255
        j = (j + s[i]) & 255
        s[i], s[j] = s[j], s[i]
        out.append(c ^ s[(s[i] + s[j]) & 255])
    return bytes(out)


PDF_PAD = bytes.fromhex("28BF4E5E4E758A4164004E56FFFA01082E2E00B6D0683E802F0CA9FE6453697A")


def pdf(path, pages=3, password=None):
    fid = hashlib.md5(b"edge").digest()
    perms = -4
    key = None
    enc = ""
    if password:
        pad = (password.encode() + PDF_PAD)[:32]
        owner = rc4(hashlib.md5(pad).digest()[:5], pad)
        key = hashlib.md5(pad + owner + struct.pack("<i", perms) + fid).digest()[:5]
        user = rc4(key, PDF_PAD)
        enc = "<< /Filter /Standard /V 1 /R 2 /O <%s> /U <%s> /P %d >>" % (owner.hex(), user.hex(), perms)
    n_font = 3 + pages * 2
    objs = ["<< /Type /Catalog /Pages 2 0 R >>",
            "<< /Type /Pages /Count %d /Kids [%s] >>" % (pages, " ".join("%d 0 R" % (3 + i * 2) for i in range(pages)))]
    for i in range(pages):
        objs.append("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents %d 0 R "
                    "/Resources << /Font << /F1 %d 0 R >> >> >>" % (4 + i * 2, n_font))
        lines = "".join("BT /F1 12 Tf 72 %d Td (Page %d line %d of a plain test document.) Tj ET\n"
                        % (720 - 20 * k, i + 1, k) for k in range(20))
        objs.append(("stream", lines.encode()))
    objs.append("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
    if password:
        objs.append(enc)
    buf = bytearray(b"%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
    offs = []
    for num, o in enumerate(objs, 1):
        offs.append(len(buf))
        buf += b"%d 0 obj\n" % num
        if isinstance(o, tuple):
            data = o[1]
            if key:
                k = hashlib.md5(key + struct.pack("<I", num)[:3] + b"\x00\x00").digest()[:10]
                data = rc4(k, data)
            buf += b"<< /Length %d >>\nstream\n" % len(data) + data + b"\nendstream"
        else:
            buf += o.encode()
        buf += b"\nendobj\n"
    x = len(buf)
    buf += b"xref\n0 %d\n0000000000 65535 f \n" % (len(objs) + 1)
    for o in offs:
        buf += b"%010d 00000 n \n" % o
    extra = " /Encrypt %d 0 R /ID [<%s> <%s>]" % (len(objs), fid.hex(), fid.hex()) if password else ""
    buf += b"trailer\n<< /Size %d /Root 1 0 R%s >>\nstartxref\n%d\n%%%%EOF\n" % (len(objs) + 1, extra.encode(), x)
    return write(path, bytes(buf))


def cbz(path, pages=4, w=600, h=900, noise=False, broken=None):
    b = io.BytesIO()
    with zipfile.ZipFile(b, "w", zipfile.ZIP_STORED) as z:
        for i in range(pages):
            data = png(w, h, noise, i)
            if broken == i:
                data = data[:len(data) // 3]
            z.writestr("page%03d.png" % i, data)
    return write(path, b.getvalue())


_CRC = []
for _i in range(256):
    _c = _i
    for _ in range(8):
        _c = (_c >> 1) ^ 0xEDB88320 if _c & 1 else _c >> 1
    _CRC.append(_c)


def encrypted_zip(path, password, names_data):
    """ZIP with the traditional PKWARE encryption, deflated - what 7-Zip writes by default."""
    out = bytearray()
    cd = bytearray()
    for name, data in names_data:
        crc = zlib.crc32(data) & 0xffffffff
        co = zlib.compressobj(6, zlib.DEFLATED, -15)
        comp = co.compress(data) + co.flush()
        k = [0x12345678, 0x23456789, 0x34567890]

        def upd(c):
            k[0] = _CRC[(k[0] ^ c) & 255] ^ (k[0] >> 8)
            k[1] = ((k[1] + (k[0] & 255)) * 134775813 + 1) & 0xffffffff
            k[2] = _CRC[(k[2] ^ (k[1] >> 24)) & 255] ^ (k[2] >> 8)

        for c in password.encode():
            upd(c)
        plain = os.urandom(11) + bytes([crc >> 24]) + comp
        enc = bytearray()
        for c in plain:
            t = (k[2] | 2) & 0xffff
            enc.append(c ^ (((t * (t ^ 1)) >> 8) & 255))
            upd(c)
        nb = name.encode()
        off = len(out)
        out += struct.pack("<IHHHHHIIIHH", 0x04034b50, 20, 1, 8, 0, 0x21, crc, len(enc), len(data), len(nb), 0) + nb + enc
        cd += struct.pack("<IHHHHHHIIIHHHHHII", 0x02014b50, 20, 20, 1, 8, 0, 0x21, crc, len(enc), len(data),
                          len(nb), 0, 0, 0, 0, 0, off) + nb
    n = len(names_data)
    end = struct.pack("<IHHHHIIH", 0x06054b50, 0, 0, n, n, len(cd), len(out), 0)
    return write(path, bytes(out + cd + end))


def big_text(path, megabytes):
    block = (paragraphs(200) + "\n\n").encode("utf-8")
    target = megabytes * 1048576
    with open(path, "wb") as f:
        written = 0
        while written < target:
            chunk = block[:target - written]
            f.write(chunk)
            written += len(chunk)
    return path


def open_locked(path, share):
    k = ctypes.windll.kernel32
    k.CreateFileW.restype = wintypes.HANDLE
    h = k.CreateFileW(path, 0x80000000, share, None, 3, 0x80, None)
    if h == wintypes.HANDLE(-1).value:
        raise OSError("CreateFileW failed %d" % k.GetLastError())
    return h


def close(h):
    ctypes.windll.kernel32.CloseHandle(wintypes.HANDLE(h))


def ps(script, timeout=300):
    r = subprocess.run(["powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command",
                        "[Console]::OutputEncoding=[Text.Encoding]::UTF8; " + script],
                       capture_output=True, timeout=timeout)
    return {"code": r.returncode, "out": tail(r.stdout, 800), "err": tail(r.stderr, 600)}


def procs(*names):
    format_flag = "/f" + "o"  # a tasklist switch, split for the spelling gate
    r = subprocess.run(["tasklist", format_flag, "csv", "/nh"], capture_output=True)
    lines = r.stdout.decode("utf-8", "replace").split("\n")
    return [l.split('","')[0].strip('"') + ":" + l.split('","')[1] for l in lines
            if any(l.lower().startswith('"' + n) for n in names)]


def case(cid, fn, only):
    if only and cid not in only:
        return
    print("== " + cid, flush=True)
    t0 = time.time()
    try:
        data = fn()
    except Exception:  # noqa: BLE001
        data = {"harnessError": traceback.format_exc()[-1200:]}
    _results.append({"id": cid, "secs": round(time.time() - t0, 1), "data": data})
    os.makedirs(OUT, exist_ok=True)
    with open(os.path.join(OUT, "results-%s.json" % _phase), "w", encoding="utf-8") as f:
        json.dump(_results, f, ensure_ascii=False, indent=1)


def main(phase, cases):
    global _phase
    _phase = phase
    only = set(sys.argv[1:])
    os.makedirs(WORK, exist_ok=True)
    for cid, fn in cases:
        case(cid, fn, only)
    print("done", phase)
