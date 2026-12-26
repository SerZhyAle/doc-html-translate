"""Phase A: non-elevated cases on a machine with no Tesseract, 7-Zip or Calibre."""
import io
import os
import re
import shutil
import subprocess
import threading
import time
import urllib.parse
import zipfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json

from common import *  # noqa: F403


def e01():
    d = fresh("e01")
    name = "Книга 📚 ╔═╗ שלום 100% #1 & (a) '!; {x} [y] ^=+~`@$,.txt"
    src = write(os.path.join(d, name), paragraphs(100))
    r = convert(src, "--multipage")
    links = {}
    for od in [x for x in os.listdir(d) if os.path.isdir(os.path.join(d, x))]:
        idx = os.path.join(d, od, "index.html")
        html = open(idx, encoding="utf-8").read()
        hrefs = [h for h in re.findall(r'href="([^"]+)"', html) if not h.startswith(("#", "data:", "http", "javascript"))]
        missing = [h for h in hrefs if not os.path.exists(os.path.join(d, od, urllib.parse.unquote(h.split("#")[0])))]
        links = {"hrefs": len(hrefs), "missing": missing[:5], "outputName": od}
    return {"run": r, "links": links}


def e02():
    d = fresh("e02")
    frame = "╔════════════════════════╗\n║  Привет из командной строки  ║\n╚════════════════════════╝\n"
    text = frame + "\n" + "Это обычный русский текст, набранный в старой программе для DOS. " * 6
    a = write(os.path.join(d, "dos-russian.txt"), text.encode("cp866"))
    art = ("█▀▀▀▀▀▀▀▀▀▀█\n█  README  █\n█▄▄▄▄▄▄▄▄▄▄█\n" * 4 + "Release notes. Run setup.exe and enjoy.\n")
    b = write(os.path.join(d, "art-cp437.nfo"), art.encode("cp437"))
    c = write(os.path.join(d, "frames-only-ru.txt"), ("┌───┬───┐\n│ да │нет │\n└───┴───┘\n" * 10).encode("cp866"))
    out = {}
    for key, src, want in (("russian", a, ["Привет", "╔", "обычный"]), ("cp437art", b, ["█", "▀", "Release notes"]),
                           ("frames", c, ["┌", "да", "нет"])):
        od = os.path.join(d, key)
        r = convert(src, "--folder", od)
        t = page_text(od)
        body = re.sub(r"(?s)<(style|script)[^>]*>.*?</\1>", "", t)
        body = re.sub(r"<[^>]+>", " ", body)
        out[key] = {"run": r, "found": {w: (w in t) for w in want}, "sample": " ".join(body.split())[:300]}
    return out


def e03():
    out = {}
    for i, name in enumerate([".txt", "CON.txt", "..book..txt", "book. .txt", "nul.epub.txt"]):
        d = fresh("e03_%d" % i)
        p = os.path.join(d, name)
        with open("\\\\?\\" + p, "w", encoding="utf-8") as f:
            f.write(paragraphs(3))
        r = convert(p)
        out[name] = {"run": r, "outputs": outputs(d)}
    return out


def e04():
    d = fresh("e04")
    deep = d
    for i in range(6):
        deep = os.path.join(deep, ("очень-длинная-папка-%d-" % i) + "x" * 30)
    os.makedirs("\\\\?\\" + deep, exist_ok=True)
    out = {"inputDirLen": len(deep)}
    t = os.path.join(deep, "книга.txt")
    with open("\\\\?\\" + t, "w", encoding="utf-8") as f:
        f.write(paragraphs(40))
    e = os.path.join(d, "s.epub")
    epub(e)
    shutil.copy(e, "\\\\?\\" + os.path.join(deep, "book.epub"))
    pdf(os.path.join(d, "s.pdf"))
    shutil.copy(os.path.join(d, "s.pdf"), "\\\\?\\" + os.path.join(deep, "doc.pdf"))
    for n in ("книга.txt", "book.epub", "doc.pdf"):
        p = os.path.join(deep, n)
        r = convert(p)
        od = "\\\\?\\" + os.path.splitext(p)[0]
        out[n] = {"pathLen": len(p), "run": r, "indexExists": os.path.exists(od + "\\index.html")}
    return out


def e05():
    d = fresh("e05")
    pdf(os.path.join(d, "a.pdf"))
    epub(os.path.join(d, "b.epub"))
    shutil.copy(os.path.join(d, "a.pdf"), os.path.join(d, "pdf-named.txt"))
    shutil.copy(os.path.join(d, "b.epub"), os.path.join(d, "epub-named.txt"))
    b = io.BytesIO()
    with zipfile.ZipFile(b, "w", zipfile.ZIP_DEFLATED) as z:
        z.writestr("[Content_Types].xml", "<Types/>")
        z.writestr("word/document.xml", "<w/>" * 100)
    write(os.path.join(d, "docx-named.epub"), b.getvalue())
    write(os.path.join(d, "exe-named.pdf"), open(EXE, "rb").read()[:1000000])
    write(os.path.join(d, "exe-named.txt"), open(EXE, "rb").read()[:1000000])
    write(os.path.join(d, "png-named.txt"), png(200, 200, True))
    out = {}
    for n in ("pdf-named.txt", "epub-named.txt", "docx-named.epub", "exe-named.pdf", "exe-named.txt", "png-named.txt"):
        od = os.path.join(d, "o_" + n.replace(".", "_"))
        r = convert(os.path.join(d, n), "--folder", od)
        out[n] = {"run": r, "produced": tree(od, 4), "sample": page_text(od)[-300:] if os.path.exists(od) else None}
    return out


def e06():
    d = fresh("e06")
    epub(os.path.join(d, "ok.epub"), 8)
    pdf(os.path.join(d, "ok.pdf"), 8)
    cbz(os.path.join(d, "ok.cbz"), 6, noise=True, w=200, h=300)
    for n in ("ok.epub", "ok.pdf", "ok.cbz"):
        data = open(os.path.join(d, n), "rb").read()
        write(os.path.join(d, "trunc-" + n), data[:len(data) // 2])
    cbz(os.path.join(d, "onebroken.cbz"), 5, broken=2)
    b = io.BytesIO()
    with zipfile.ZipFile(b, "w") as z:
        z.writestr("readme.txt", "no pictures here")
    write(os.path.join(d, "nopictures.cbz"), b.getvalue())
    write(os.path.join(d, "spaces.txt"), "   \n\n\t\n   ")
    write(os.path.join(d, "zero.epub"), b"")
    out = {}
    for n in ("trunc-ok.epub", "trunc-ok.pdf", "trunc-ok.cbz", "onebroken.cbz", "nopictures.cbz", "spaces.txt", "zero.epub"):
        od = os.path.join(d, "o_" + n.replace(".", "_"))
        r = convert(os.path.join(d, n), "--folder", od)
        out[n] = {"run": r, "outputs": outputs(od) if os.path.exists(od) else None}
    return out


def e07():
    d = fresh("e07")
    enc = ('<?xml version="1.0"?><encryption xmlns="urn:oasis:names:tc:opendocument:xmlns:container" '
           'xmlns:enc="http://www.w3.org/2001/04/xmlenc#">'
           + "".join('<enc:EncryptedData><enc:EncryptionMethod Algorithm="http://www.w3.org/2001/04/xmlenc#aes128-cbc"/>'
                     '<enc:CipherData><enc:CipherReference URI="OEBPS/c%d.xhtml"/></enc:CipherData></enc:EncryptedData>' % i
                     for i in range(3)) + "</encryption>")
    epub(os.path.join(d, "drm.epub"), 3, {"META-INF/encryption.xml": enc, "META-INF/rights.xml": "<rights/>"}, scramble=True)
    encrypted_zip(os.path.join(d, "locked.cbz"), "secret123", [("p%d.png" % i, png(300, 400, True, i)) for i in range(3)])
    pdf(os.path.join(d, "password.pdf"), 3, password="secret123")
    out = {}
    for n in ("drm.epub", "locked.cbz", "password.pdf"):
        od = os.path.join(d, "o_" + n.replace(".", "_"))
        r = convert(os.path.join(d, n), "--folder", od)
        t = page_text(od) if os.path.exists(od) else ""
        out[n] = {"run": r, "outputs": outputs(od) if os.path.exists(od) else None,
                  "replacementChars": t.count("\ufffd"), "bodySample": re.sub(r"(?s)^.*<body[^>]*>", "", t)[:200]}
    return out


def e09():
    d = fresh("e09")
    out = {}
    for mb, label in ((99, "under"), (101, "over")):
        src = big_text(os.path.join(d, "big-%s.txt" % label), mb)
        for exe, arch in ((EXE, "x64"), (EXE86, "x86")):
            od = os.path.join(d, "o_%s_%s" % (label, arch))
            r = convert(src, "--folder", od, exe=exe, timeout=900)
            r["err"] = r["err"][:300] + (" .. " + r["err"][-300:] if len(r["err"]) > 600 else "")
            out["%s-%s" % (label, arch)] = {"run": r, "outputs": outputs(od) if os.path.exists(od) else None}
            shutil.rmtree(od, ignore_errors=True)
    shutil.rmtree(d, ignore_errors=True)
    return out


def e10():
    d = fresh("e10")
    ro = os.path.join(d, "readonly")
    os.makedirs(ro)
    src = epub(os.path.join(ro, "book.epub"))
    user = os.environ["USERNAME"]
    deny = subprocess.run(["icacls", ro, "/deny", user + ":(OI)(CI)(WD,AD)"], capture_output=True).returncode
    try:
        r = convert(src)
        r_other = convert(src, "--folder", os.path.join(d, "elsewhere"))
    finally:
        subprocess.run(["icacls", ro, "/remove:d", user], capture_output=True)
    return {"icacls": deny, "beside": r, "otherFolder": r_other, "readonlyContent": tree(ro)}


def e11():
    d = fresh("e11")
    src = epub(os.path.join(d, "busy.epub"))
    h = open_locked(src, 0)
    try:
        r = convert(src)
    finally:
        close(h)
    return {"run": r, "outputs": outputs(d)}


def e12():
    d = fresh("e12")
    src = write(os.path.join(d, "doc.txt"), paragraphs(120))
    first = convert(src, "--multipage")
    od = os.path.join(d, "doc")
    pages = sorted(f for f in os.listdir(od) if f.endswith(".html") and f != "index.html")
    h = open_locked(os.path.join(od, pages[1]), 1)
    try:
        forced = convert(src, "--multipage", "--force")
        state = {"marker": marker(od), "files": tree(od, 12)}
        again = convert(src, "--multipage")
    finally:
        close(h)
    after = convert(src, "--multipage")
    return {"first": first["code"], "held": pages[1], "forced": forced, "stateWhileHeld": state,
            "plainRunWhileHeld": again, "afterRelease": after, "final": outputs(d)}


def e13():
    d = fresh("e13")
    src = write(os.path.join(d, "doc.txt"), paragraphs(60))
    convert(src)
    od = os.path.join(d, "doc")
    mine = [os.path.join(od, "my notes.txt"), os.path.join(od, "translated-by-me", "index_ru.html")]
    for p in mine:
        write(p, "my own work")
    forced = convert(src, "--force")
    after_force = [os.path.exists(p) for p in mine]
    for p in mine:
        write(p, "my own work")
    other = convert(src, "--multipage")
    after_opts = [os.path.exists(p) for p in mine]
    for p in mine:
        write(p, "my own work")
    time.sleep(1.1)
    write(src, paragraphs(61))
    changed = convert(src, "--multipage")
    return {"force": forced, "userFilesAfterForce": after_force, "optionsChange": other,
            "userFilesAfterOptionsChange": after_opts, "sourceEdited": changed,
            "userFilesAfterSourceEdit": [os.path.exists(p) for p in mine]}


def e22():
    d = fresh("e22")
    src = write(os.path.join(d, "doc.txt"), paragraphs(60))
    convert(src)
    od = os.path.join(d, "doc")
    mp = os.path.join(od, ".doc-html-translate.json")
    m = json.load(open(mp, encoding="utf-8"))
    del m["complete"]
    os.chmod(mp, 0o666)
    subprocess.run(["attrib", "-h", mp], capture_output=True)
    json.dump(m, open(mp, "w", encoding="utf-8"))
    pid = [p.split(":")[1] for p in procs("explorer.exe")]
    write(os.path.join(od, ".doc-html-translate.lock"), "%s\n" % pid[0])
    r = convert(src)
    f = convert(src, "--force")
    return {"unrelatedPid": pid[0], "process": "explorer.exe", "run": r, "force": f, "marker": marker(od)}


def e23():
    d = fresh("e23")
    src = big_text(os.path.join(d, "doc.txt"), 25)
    t0 = time.time()
    a = ["convert", src, "--noopen", "--multipage"]
    p1 = start(a)
    p2 = start(a)
    r2 = finish(p2, t0, a, 600)
    r1 = finish(p1, t0, a, 600)
    for r in (r1, r2):
        r["out"] = r["out"][-200:]
    return {"first": r1, "second": r2, "outputs": outputs(d)}


def e25():
    d = fresh("e25")
    old = [os.path.join(ROOT, "old", f) for f in os.listdir(os.path.join(ROOT, "old")) if f.endswith("x64.exe")][0]
    e = epub(os.path.join(d, "book.epub"))
    t = write(os.path.join(d, "Заметки №1.txt"), paragraphs(90))
    p = pdf(os.path.join(d, "doc.pdf"), 4)
    out = {"oldVersion": run(["-version"], exe=old)["out"]}
    for src, extra in ((e, []), (t, ["--multipage"]), (p, [])):
        o = run(["-noopen"] + [x.replace("--", "-") for x in extra] + [src], exe=old)
        before = outputs(d)
        n = convert(src, *extra)
        out[os.path.basename(src)] = {"old": o["code"], "new": n}
    out["outputs"] = outputs(d)
    return out


def e28():
    d = fresh("e28")
    write(os.path.join(d, "book.mobi"), b"\x00" * 60 + b"BOOKMOBI" + b"\x00" * 4000)
    write(os.path.join(d, "book.azw3"), b"\x00" * 60 + b"BOOKMOBI" + b"\x00" * 4000)
    write(os.path.join(d, "comic.cbr"), b"Rar!\x1a\x07\x00" + b"\x00" * 4000)
    write(os.path.join(d, "comic.cb7"), b"7z\xbc\xaf\x27\x1c" + b"\x00" * 4000)
    write(os.path.join(d, "picture.png"), png(400, 200))
    cbz(os.path.join(d, "comic.cbz"), 2)
    out = {}
    for n in ("book.mobi", "book.azw3", "comic.cbr", "comic.cb7", "picture.png", "comic.cbz"):
        od = os.path.join(d, "o_" + n.replace(".", "_"))
        r = convert(os.path.join(d, n), "--folder", od)
        out[n] = {"run": r, "outputs": outputs(od) if os.path.exists(od) else None}
    out["doctor"] = run(["doctor"])
    return out


class FakeOllama:
    def __init__(self, answers_before_death):
        self.left = answers_before_death
        self.seen = 0
        outer = self

        class H(BaseHTTPRequestHandler):
            def log_message(self, *a):
                pass

            def reply(self, obj):
                b = json.dumps(obj).encode()
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(b)))
                self.end_headers()
                self.wfile.write(b)

            def do_GET(self):
                self.reply({"models": [{"name": "gemma3:12b", "model": "gemma3:12b"}]})

            def do_POST(self):
                req = json.loads(self.rfile.read(int(self.headers.get("Content-Length", 0))) or b"{}")
                prompt = req.get("prompt", "")
                if not prompt:
                    return self.reply({"response": "", "done": True})
                if outer.left is not None and outer.left <= 0:
                    self.connection.close()
                    threading.Thread(target=outer.stop, daemon=True).start()
                    return
                if outer.left is not None:
                    outer.left -= 1
                outer.seen += 1
                items = re.findall(r"(?m)^(\d+)[.)]\s+(.*)$", prompt)
                if items:
                    text = "\n".join("%s. ПЕРЕВОД %s" % (n, t) for n, t in items)
                else:
                    text = "ПЕРЕВОД одиночного текста"
                self.reply({"response": text, "done": True})

        self.srv = ThreadingHTTPServer(("127.0.0.1", 11434), H)
        threading.Thread(target=self.srv.serve_forever, daemon=True).start()

    def stop(self):
        self.srv.shutdown()
        self.srv.server_close()


def e18():
    d = fresh("e18")
    src = write(os.path.join(d, "doc.txt"), paragraphs(150, "Paragraph"))
    none = convert(src, "--ollama", "--folder", os.path.join(d, "noserver"), timeout=300)
    none_out = outputs(os.path.join(d, "noserver"))
    s = FakeOllama(3)
    died = convert(src, "--ollama", "--multipage", timeout=600)
    od = os.path.join(d, "doc")
    state = {"marker": marker(od), "translatedInPages": page_text(od).count("ПЕРЕВОД"), "answers": s.seen}
    try:
        s.stop()
    except Exception:  # noqa: BLE001
        pass
    s2 = FakeOllama(None)
    again = convert(src, "--ollama", "--multipage", timeout=600)
    s2.stop()
    return {"noServer": none, "noServerOutput": none_out, "diesMidway": died, "afterDeath": state,
            "nextRun": again, "nextAnswers": s2.seen, "translatedAfter": page_text(od).count("ПЕРЕВОД")}


main("a", [("E01", e01), ("E02", e02), ("E03", e03), ("E04", e04), ("E05", e05), ("E06", e06), ("E07", e07),
           ("E09", e09), ("E10", e10), ("E11", e11), ("E12", e12), ("E13", e13), ("E18", e18), ("E22", e22),
           ("E23", e23), ("E25", e25), ("E28", e28)])
