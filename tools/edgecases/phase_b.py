"""Phase B: elevated cases - folder protection, full disks, clock, share, firewall, pulled drive."""
import datetime
import os
import shutil
import subprocess
import time

from common import *  # noqa: F403


def diskpart(lines):
    s = write(os.path.join(WORK, "dp.txt"), "\n".join(lines) + "\n")
    r = subprocess.run(["diskpart", "/s", s], capture_output=True)
    return r.returncode


def vhd(name, mb, letter):
    p = os.path.join(WORK, name + ".vhdx")
    if os.path.exists(p):
        diskpart(['select vdisk file="%s"' % p, "detach vdisk"])
        os.remove(p)
    code = diskpart(['create vdisk file="%s" maximum=%d type=fixed' % (p, mb), "attach vdisk",
                     "create partition primary", "format fs=ntfs quick label=%s" % name, "assign letter=%s" % letter])
    time.sleep(3)
    return p, code, letter + ":\\"


def detach(p):
    diskpart(['select vdisk file="%s"' % p, "detach vdisk"])
    try:
        os.remove(p)
    except OSError:
        pass


def e08():
    docs = os.path.join(os.environ["USERPROFILE"], "Documents")
    d = os.path.join(docs, "szaedge-e08")
    shutil.rmtree(d, ignore_errors=True)
    os.makedirs(d)
    src = epub(os.path.join(d, "book.epub"))
    before = ps("(Get-MpPreference).EnableControlledFolderAccess")["out"]
    on = ps("Set-MpPreference -EnableControlledFolderAccess Enabled; (Get-MpPreference).EnableControlledFolderAccess")
    time.sleep(5)
    try:
        r = convert(src)
        listing = tree(d, 8)
        elsewhere = convert(src, "--folder", os.path.join(WORK, "e08out"))
        events = ps("Get-WinEvent -LogName 'Microsoft-Windows-Windows Defender/Operational' -MaxEvents 40 | "
                    "? Id -eq 1123 | ? Message -match 'doc-html' | Select -First 1 | % { 'blocked event 1123' }")
    finally:
        off = ps("Set-MpPreference -EnableControlledFolderAccess %s; (Get-MpPreference).EnableControlledFolderAccess"
                 % ("Disabled" if before.strip() in ("0", "") else before.strip()))
        shutil.rmtree(d, ignore_errors=True)
    return {"before": before, "on": on, "beside": r, "content": listing, "otherFolder": elsewhere,
            "defender": events, "restored": off}


def e14():
    d = fresh("e14")
    src = cbz(os.path.join(d, "big.cbz"), 30, w=900, h=1200, noise=True)
    p, code, root = vhd("SZAFULL", 48, "V")
    try:
        r = convert(src, "--folder", root + "out")
        state = outputs(root + "out") if os.path.exists(root + "out") else None
        again = convert(src, "--folder", root + "out")
    finally:
        detach(p)
    return {"diskpart": code, "sourceBytes": os.path.getsize(src), "run": r, "outputs": state, "secondRun": again}


def e15():
    d = fresh("e15")
    e = epub(os.path.join(d, "book.epub"), 6)
    pd = pdf(os.path.join(d, "doc.pdf"), 20)
    c = cbz(os.path.join(d, "comic.cbz"), 8, noise=True)
    p, code, root = vhd("SZATEMP", 16, "W")
    out = {"diskpart": code}
    try:
        tmp = root + "tmp"
        os.makedirs(tmp)
        try:
            with open(root + "filler", "wb") as f:
                while True:
                    f.write(b"\x00" * 65536)
        except OSError:
            pass
        try:
            with open(root + "filler2", "wb") as f:
                while True:
                    f.write(b"\x00" * 512)
                    f.flush()
        except OSError:
            pass
        env = {"TEMP": tmp, "TMP": tmp}
        for src in (e, pd, c):
            od = os.path.join(d, "o_" + os.path.basename(src).replace(".", "_"))
            out[os.path.basename(src)] = {"run": convert(src, "--folder", od, env=env),
                                          "outputs": outputs(od) if os.path.exists(od) else None}
    finally:
        detach(p)
    return out


def e17():
    d = fresh("e17")
    src = write(os.path.join(d, "doc.txt"), paragraphs(40, "Paragraph"))
    rule = "szaedge-block"
    keydir = os.path.join(os.environ["LOCALAPPDATA"], "doc-html-translate")
    had = os.path.exists(os.path.join(keydir, "google_api.key.dpapi"))
    if not had:
        write(os.path.join(keydir, "google_api.key"), "not-a-real-key")
    ps("New-NetFirewallRule -DisplayName '%s' -Direction Outbound -Action Block -Program '%s' | Out-Null" % (rule, EXE))
    try:
        dl = run(["ocr", "download", "--lang", "deu"], timeout=300)
        g = convert(src, "--google", "--max-cost", "1", "--folder", os.path.join(d, "g"),
                    env={"GOOGLE_API_KEY": "not-a-real-key"}, timeout=300)
    finally:
        ps("Remove-NetFirewallRule -DisplayName '%s'" % rule)
        if not had:
            for n in ("google_api.key", "google_api.key.dpapi"):
                if os.path.exists(os.path.join(keydir, n)):
                    os.remove(os.path.join(keydir, n))
    return {"download": dl, "google": g, "googleOutput": outputs(os.path.join(d, "g"))}


def e19():
    d = fresh("e19")
    src = epub(os.path.join(d, "book.epub"))
    real = datetime.datetime.now()
    t0 = time.monotonic()
    ps("Stop-Service w32time -Force -ErrorAction SilentlyContinue; Set-Date '2001-01-15 12:00' | Out-Null")
    try:
        year = ps("(Get-Date).Year")["out"]
        dl = run(["ocr", "download", "--lang", "fra"], timeout=300)
        conv = convert(src)
        reuse = convert(src)
    finally:
        back = real + datetime.timedelta(seconds=time.monotonic() - t0)
        ps("Set-Date ([datetime]'%s') | Out-Null; Start-Service w32time -ErrorAction SilentlyContinue; "
           "w32tm /resync /force" % back.strftime("%Y-%m-%d %H:%M:%S"))
    return {"yearDuring": year, "download": dl, "convert": conv, "reuse": reuse,
            "clockAfter": ps("Get-Date -Format s")["out"]}


def e20():
    d = fresh("e20")
    share = os.path.join(d, "share")
    os.makedirs(share)
    epub(os.path.join(share, "book.epub"))
    mk = ps("New-SmbShare -Name szaedge -Path '%s' -ReadAccess Everyone | Out-Null" % share)
    try:
        unc = "\\\\localhost\\szaedge\\book.epub"
        r = convert(unc)
        other = convert(unc, "--folder", os.path.join(d, "out"))
    finally:
        ps("Remove-SmbShare -Name szaedge -Force")
    return {"share": mk, "beside": r, "otherFolder": other, "shareContent": tree(share)}


main("b", [("E08", e08), ("E14", e14), ("E15", e15), ("E17", e17), ("E19", e19), ("E20", e20)])
