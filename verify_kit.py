#!/usr/bin/env python3
"""Сверка установщика и архивов для установки без сети, которые раздаёт сервис dbtun, с этим исходным кодом.
Вызывает verify.sh; только стандартная библиотека Python 3.8+.

Установщик сервис отдаёт из agent/install/install.sh, подставив шесть значений вместо '@@ИМЯ@@': адрес сервиса,
версию, регион, идентификатор и открытый ключ подписи региона, признак архива без сети. Всё остальное — байт в байт.
Здесь значения берутся из скачанного файла и проверяются (адрес и версия — ожидаемые, ключ — открытый ключ региона
из agent/internal/region/keys/prod), шаблон заполняется ими так же, как это делает сервис, и сравнивается со
скачанным. Архив без сети: установщик (адреса сервиса в нём нет, файлы рядом), SHA256SUMS и подпись — те же, что
у выпуска на сервисе, остальные файлы — по SHA256SUMS, лишних файлов нет.

    python3 verify_kit.py installer FILE --service URL --version V [--label NAME]
    python3 verify_kit.py bundle ARCHIVE --service URL --version V --platform P --sums SHA256SUMS [--sig FILE]

Код выхода: 0 — совпало, 1 — не совпало.
"""
from __future__ import annotations

import argparse
import base64
import hashlib
import json
import pathlib
import re
import sys
import tarfile

HERE = pathlib.Path(__file__).resolve().parent
TEMPLATE = HERE / "agent" / "install" / "install.sh"
KEYS = HERE / "agent" / "internal" / "region" / "keys" / "prod"
NAMES = ("SERVICE", "VERSION", "REGION", "SIGNER", "SIGNER_PUB", "BUNDLE")   # порядок подстановки — как у сервиса
SPKI_ED25519 = bytes.fromhex("302a300506032b6570032100")    # префикс SubjectPublicKeyInfo Ed25519 (RFC 8410)
INSTALLER, SUMS, SIG = "install.sh", "SHA256SUMS", "SHA256SUMS.sig"


class Mismatch(Exception):
    pass


def region_keys(keys_dir: pathlib.Path) -> dict[str, dict]:
    """Открытые ключи подписи регионов: идентификатор → имя, регион, SubjectPublicKeyInfo в base64 (как в установщике)."""
    out = {}
    for f in sorted(keys_dir.glob("*.json")):
        doc = json.loads(f.read_text(encoding="utf-8"))
        s = doc.get("signer") or {}
        if s.get("id") and s.get("public"):
            out[s["id"]] = {"name": doc.get("name") or f.stem, "region": doc.get("region") or "",
                            "spki": base64.b64encode(SPKI_ED25519 + base64.b64decode(s["public"])).decode()}
    return out


def check_installer(data: bytes, template: bytes, service: str, version: str, bundle: bool,
                    keys: dict[str, dict]) -> str:
    """Установщик = шаблон с подстановками сервиса и верными значениями: описание значений, иначе Mismatch."""
    try:
        text, tpl = data.decode("utf-8"), template.decode("utf-8")
    except UnicodeDecodeError:
        raise Mismatch("not UTF-8 text") from None
    got, lines = text.split("\n"), tpl.split("\n")
    vals: dict[str, str] = {}
    for i, line in enumerate(lines):                         # значения — в тех же строках, где в шаблоне метки
        for n in NAMES:
            if line == f"{n}='@@{n}@@'":
                m = re.fullmatch(n + r"='([^'\n]*)'", got[i]) if i < len(got) else None
                if not m:
                    raise Mismatch(f"line {i + 1}: expected {n}='...' as in agent/install/install.sh")
                vals[n] = m.group(1)
    if set(vals) != set(NAMES):
        raise Mismatch(f"agent/install/install.sh has no lines for {sorted(set(NAMES) - set(vals))}")
    rendered = tpl
    for n in NAMES:
        rendered = rendered.replace(f"'@@{n}@@'", f"'{vals[n]}'")
    if rendered != text:
        for i, (a, b) in enumerate(zip(rendered.split("\n"), got)):
            if a != b:
                raise Mismatch(f"line {i + 1} differs from agent/install/install.sh: {b[:100]!r}")
        raise Mismatch(f"{len(got)} lines, agent/install/install.sh gives {len(rendered.split(chr(10)))}")
    for n, want in (("SERVICE", "" if bundle else service), ("VERSION", version), ("BUNDLE", "1" if bundle else "0")):
        if vals[n] != want:
            raise Mismatch(f"{n}='{vals[n]}', expected '{want}'")
    k = keys.get(vals["SIGNER"])
    if not k:
        raise Mismatch(f"SIGNER='{vals['SIGNER']}' is not a region key in agent/internal/region/keys/prod")
    if vals["SIGNER_PUB"] != k["spki"]:
        raise Mismatch(f"SIGNER_PUB is not the public key of {k['name']} from agent/internal/region/keys/prod")
    if vals["REGION"] != k["region"]:
        raise Mismatch(f"REGION='{vals['REGION']}', the key {k['name']} is for '{k['region']}'")
    where = f"service {vals['SERVICE']}" if vals["SERVICE"] else "no service address (files next to it)"
    return f"= agent/install/install.sh: {where}, version {version}, region {k['region']}, key {k['name']}"


def parse_sums(text: str) -> dict[str, str]:
    out = {}
    for line in text.splitlines():
        parts = line.split()
        if len(parts) == 2:
            out[parts[1].lstrip("*")] = parts[0]
    return out


def check_bundle(path: pathlib.Path, template: bytes, service: str, version: str, platform: str, sums: bytes,
                 sig: bytes | None, keys: dict[str, dict]) -> str:
    """Архив без сети: только ожидаемые файлы, установщик — шаблон с подстановками, остальное — по SHA256SUMS."""
    table = parse_sums(sums.decode("utf-8"))
    top = f"dbtun-kit-{version}-{platform}"
    want = {INSTALLER, SUMS, "KIT", f"dbtun-prep-{platform}"} | {n for n in table if n.startswith("dbtun-collector-")}
    if sig is not None:
        want.add(SIG)
    seen: set[str] = set()
    inst = ""
    with tarfile.open(path, "r:gz") as tar:
        for m in tar.getmembers():
            if m.name == top and m.isdir():
                continue
            name = m.name[len(top) + 1:] if m.name.startswith(top + "/") else ""
            if not m.isfile() or not name or "/" in name or name not in want or name in seen:
                raise Mismatch(f"unexpected entry {m.name!r}")
            seen.add(name)
            data = tar.extractfile(m).read()
            if name == INSTALLER:
                try:
                    inst = check_installer(data, template, service, version, True, keys)
                except Mismatch as e:
                    raise Mismatch(f"{INSTALLER}: {e}") from None
            elif name == SUMS:
                if data != sums:
                    raise Mismatch(f"{SUMS} differs from the release on the service")
            elif name == SIG:
                if data != sig:
                    raise Mismatch(f"{SIG} differs from the release on the service")
            elif hashlib.sha256(data).hexdigest() != table.get(name):
                raise Mismatch(f"{name}: not the file from {SUMS}")
    if seen != want:
        raise Mismatch(f"missing {sorted(want - seen)}")
    return f"{len(seen)} files as in the release; install.sh {inst.split(': ', 1)[1]}"


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("what", choices=("installer", "bundle"))
    ap.add_argument("file")
    ap.add_argument("--service", required=True)
    ap.add_argument("--version", required=True)
    ap.add_argument("--label", default="")
    ap.add_argument("--platform", default="")
    ap.add_argument("--sums", default="")
    ap.add_argument("--sig", default="")
    a = ap.parse_args(argv)
    path = pathlib.Path(a.file)
    label = a.label or path.name
    template, keys = TEMPLATE.read_bytes(), region_keys(KEYS)
    try:
        if a.what == "installer":
            note = check_installer(path.read_bytes(), template, a.service.rstrip("/"), a.version, False, keys)
        else:
            sig = pathlib.Path(a.sig).read_bytes() if a.sig else None
            note = check_bundle(path, template, a.service.rstrip("/"), a.version, a.platform,
                                pathlib.Path(a.sums).read_bytes(), sig, keys)
    except (Mismatch, OSError, tarfile.TarError, ValueError) as e:
        print(f"DIFF    {label}  {e}")
        return 1
    print(f"OK      {label}  {note}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
