"""Regenerate the source dependency inventory after downloading Go modules."""
import csv
import json
import subprocess
from pathlib import Path


def license_label(name, directory):
    if name == "github.com/modelcontextprotocol/go-sdk":
        return "MIT and Apache-2.0 transition (see upstream LICENSE)"
    for f in Path(directory).glob("[Ll][Ii][Cc][Ee][Nn][Ss][Ee]*"):
        text = f.read_text(errors="replace").lower()
        if "apache license" in text and "version 2.0" in text:
            return "Apache-2.0"
        if "permission is hereby granted, free of charge" in text:
            return "MIT"
        if "redistribution and use" in text:
            return "BSD-3-Clause" if "neither the name" in text else "BSD-2-Clause"
        if "isc license" in text:
            return "ISC"
    return "review upstream"


with open("docs/dependencies.csv","w",encoding="utf8",newline="") as out:
    writer=csv.writer(out, lineterminator="\n")
    writer.writerow(["source","module","version","declared or detected license"])
    go=subprocess.check_output(["go","list","-m","-f","{{if .Version}}{{.Path}} {{.Version}} {{.Dir}}{{end}}","all"],text=True)
    for line in go.splitlines():
        if line.strip():
            name, version, folder=line.split(" ",2)
            writer.writerow(["go",name,version,license_label(name,folder) if folder else "review upstream"])
    for path in ["web","db","db/isolated"]:
        lock=json.loads(Path(path,"package-lock.json").read_text())
        for key,value in sorted(lock["packages"].items()):
            if key:
                writer.writerow([path,key.split("node_modules/")[-1],value["version"],value.get("license","review upstream")])
