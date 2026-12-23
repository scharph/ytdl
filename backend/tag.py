"""Rewrites the tags of an audio file. Reads {path, tags, cover} as JSON from stdin."""
import base64
import json
import sys

import mutagen
from mutagen.flac import Picture
from mutagen.id3 import APIC, ID3
from mutagen.mp4 import MP4, MP4Cover

req = json.load(sys.stdin)
path = req["path"]
audio = mutagen.File(path, easy=True)
if audio is None:
    sys.exit("unsupported audio file")
if audio.tags is None:
    audio.add_tags()
for key, value in req["tags"].items():
    if value:
        audio[key] = [value]
    elif key in audio:
        del audio[key]
audio.save()

if req.get("cover"):
    data = base64.b64decode(req["cover"])
    png = data.startswith(b"\x89PNG")
    mime = "image/png" if png else "image/jpeg"
    kind = type(audio).__name__
    if kind == "EasyMP3":
        tags = ID3(path)
        tags.delall("APIC")
        tags.add(APIC(encoding=0, mime=mime, type=3, desc="", data=data))
        tags.save()
    elif kind == "EasyMP4":
        mp4 = MP4(path)
        mp4["covr"] = [MP4Cover(data, MP4Cover.FORMAT_PNG if png else MP4Cover.FORMAT_JPEG)]
        mp4.save()
    else:
        pic = Picture()
        pic.type, pic.mime, pic.data = 3, mime, data
        audio["metadata_block_picture"] = [base64.b64encode(pic.write()).decode()]
        audio.save()
