#!/usr/bin/env python3
"""Verify and download Wikimedia Commons previews of the 1909 RWS scans."""
import pathlib
import re
import sys
import time
import urllib.error
import urllib.request

ROOT = pathlib.Path(__file__).resolve().parents[1]
OUT = ROOT / "web" / "assets" / "tarot"
CARDS = [
    ("fool", "00 Fool"), ("magician", "01 Magician"),
    ("priestess", "02 High Priestess"), ("empress", "03 Empress"),
    ("emperor", "04 Emperor"), ("hierophant", "05 Hierophant"),
    ("lovers", "06 Lovers"), ("chariot", "07 Chariot"),
    ("strength", "08 Strength"), ("hermit", "09 Hermit"),
    ("wheel", "10 Wheel of Fortune"), ("justice", "11 Justice"),
    ("hanged", "12 Hanged Man"), ("death", "13 Death"),
    ("temperance", "14 Temperance"), ("devil", "15 Devil"),
    ("tower", "16 Tower"), ("star", "17 Star"), ("moon", "18 Moon"),
    ("sun", "19 Sun"), ("judgement", "20 Judgement"), ("world", "21 World"),
]
USER_AGENT = "PersonalDashboard/1.0 (local copies of verified public-domain scans)"

def get(url):
    request = urllib.request.Request(url, headers={"User-Agent": USER_AGENT})
    for attempt in range(5):
        try:
            with urllib.request.urlopen(request, timeout=90) as response:
                return response.read()
        except urllib.error.HTTPError as error:
            if error.code != 429 or attempt == 4:
                raise
            time.sleep(int(error.headers.get("Retry-After", "10")))

def main():
    metadata = []
    attribution = [
        "# Атрибуция изображений Таро", "",
        "Локально сохранены превью Wikimedia Commons оригинальных сканов Старших арканов Rider–Waite–Smith «Roses & Lilies» (1909), рисунки Pamela Colman Smith. Каждая Commons-страница описывает файл как скан оригинального издания 1909 года из личной коллекции Saskia Jansen и помечает его Public domain (PD-old-70-expired / Public Domain Mark 1.0). Использованы официальные JPEG-превью; в интерфейсе они отображаются шириной до 190 px. Полные исходные файлы и индивидуальные страницы перечислены ниже.", "",
        "| Карта | Автор | Издание | Страница Commons | Оригинальный файл | Лицензия |",
        "|---|---|---|---|---|---|",
    ]
    for index, (key, label) in enumerate(CARDS):
        page_url = "https://commons.wikimedia.org/wiki/File:RWS1909_-_" + label.replace(" ", "_") + ".jpeg"
        page_text_url = "https://r.jina.ai/http://commons.wikimedia.org/wiki/File:RWS1909_-_" + label.replace(" ", "_") + ".jpeg"
        text = ""
        for attempt in range(5):
            text = get(page_text_url + ("?codex_check=" + str(time.time_ns()) if attempt else "")).decode("utf-8", "replace")
            if ("Pamela Colman Smith" in text and "Public domain" in text and "false false" in text
                    and "PD-old-70-expired" in text and "Public Domain Mark 1.0" in text
                    and "original 1909" in text and "Roses & Lilies" in text):
                break
            time.sleep(1)
        if "original 1909" not in text or "Roses & Lilies" not in text:
            raise RuntimeError(f"1909 Roses & Lilies provenance not verified: {page_url}")
        if ("Pamela Colman Smith" not in text or "Public domain" not in text
                or "false false" not in text or "PD-old-70-expired" not in text
                or "Public Domain Mark 1.0" not in text):
            raise RuntimeError(f"author or public-domain status not verified: {page_url}")
        # The page's first image link for the card includes both a Commons thumbnail and its original file URL.
        lines = [line for line in text.splitlines() if "Image 4: File:RWS1909" in line]
        if not lines:
            lines = [line for line in text.splitlines() if "File:RWS1909" in line and "thumb.wikimedia.org" in line]
        match = re.search(r"\((https://thumb\.wikimedia\.org/[^)]+)\)\]\((https://upload\.wikimedia\.org/[^)]+)\)", lines[0]) if lines else None
        if not match:
            raise RuntimeError(f"Commons image URLs not found: {page_url}")
        thumbnail_url, original_url = match.groups()
        filename = key + ".jpeg"
        target = OUT / filename
        image = target.read_bytes() if target.exists() else get(thumbnail_url)
        if not image.startswith(b"\xff\xd8\xff"):
            raise RuntimeError(f"download is not JPEG: {key}")
        if not target.exists():
            target.write_bytes(image)
        metadata.append({
            "key": key, "filename": filename, "localPath": "/assets/tarot/" + filename,
            "artist": "Pamela Colman Smith", "edition": "Rider–Waite–Smith, Roses & Lilies (1909)",
            "sourcePage": page_url, "originalURL": original_url,
            "license": "Public domain (PD-old-70-expired; Wikimedia Commons PDM)",
        })
        attribution.append(f"| {label[3:]} | Pamela Colman Smith | Rider–Waite–Smith, Roses & Lilies (1909) | [{page_url}]({page_url}) | [Original JPEG]({original_url}) | Public domain |")
        print(f"verified {key}: provenance/author/license; downloaded {len(image)} byte Commons JPEG preview", flush=True)
        if index + 1 < len(CARDS):
            time.sleep(1)
    import json
    (OUT / "metadata.json").write_text(json.dumps(metadata, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    (OUT / "ATTRIBUTION.md").write_text("\n".join(attribution) + "\n", encoding="utf-8")
    print(f"saved and verified {len(metadata)} scans in {OUT}")

if __name__ == "__main__":
    try:
        main()
    except Exception as exc:
        print(f"asset verification/download failed: {exc}", file=sys.stderr)
        raise
