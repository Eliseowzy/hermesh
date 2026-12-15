"""Check the Host finance fixture and its Excel round trip on any platform."""
import argparse
import math
import posixpath
from pathlib import Path
from xml.etree import ElementTree as ET
from zipfile import ZipFile


def verify(path):
    with ZipFile(path) as book:
        def xml(part):
            return ET.fromstring(book.read(part))

        def require(condition, message):
            if not condition:
                raise ValueError(f"{path}: {message}")

        def links(part):
            folder, name = posixpath.split(part)
            rels = xml(f"{folder}/_rels/{name}.rels")
            return {
                rel.get("Id"): posixpath.normpath(posixpath.join(folder, rel.get("Target"))).lstrip("/")
                for rel in rels if rel.get("TargetMode") != "External"
            }

        def target(element, relationships):
            return relationships[element.attrib["{http://schemas.openxmlformats.org/officeDocument/2006/relationships}id"]]

        workbook = xml("xl/workbook.xml")
        parts = links("xl/workbook.xml")
        sheets = {s.get("name"): target(s, parts) for s in workbook.findall("./{*}sheets/{*}sheet")}
        require(len(sheets) == 6, "expected six sheets")

        def cell(sheet, address):
            found = xml(sheets[sheet]).find(f".//{{*}}c[@r='{address}']")
            require(found is not None, f"missing {sheet}!{address}")
            return found

        agent = cell("摘要", "M2")
        if agent.get("t") == "s":
            item = xml("xl/sharedStrings.xml")[int(agent.findtext("{*}v"))]
            label = "".join(item.itertext())
        else:
            label = "".join(agent.itertext())
        require(label == "Agent", "AI input lost")
        require(float(cell("Forecast", "E8").findtext("{*}v")) == 10086, "mobile input misplaced")
        summary = cell("摘要", "M3")
        require(summary.findtext("{*}f", "").replace("'", "") == "SUM(Forecast!E8:E16)", "wrong formula")
        require(math.isclose(float(summary.findtext("{*}v")), 10384.8, rel_tol=0, abs_tol=1e-8), "wrong result")

        expected = "Forecast!$E$8:$E$16"
        name = workbook.find("./{*}definedNames/{*}definedName[@name='RevenueRange']")
        require(name is not None and name.text.replace("'", "") == expected, "wrong RevenueRange")
        sheet = sheets["Forecast"]
        drawing = target(xml(sheet).find("{*}drawing"), links(sheet))
        chart = target(xml(drawing).find(".//{*}chart"), links(drawing))
        series = xml(chart).find(".//{*}ser")
        require(series is not None and any(
            ref.text.replace("'", "") == expected for ref in series.findall("./{*}val/{*}numRef/{*}f")
        ), "wrong first chart series")
        print(f"{path.name} OK  Forecast!E8=10086  摘要!M2=Agent  摘要!M3=10384.8  RevenueRange and chart={expected}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("workbooks", nargs="+", type=Path)
    for filename in parser.parse_args().workbooks:
        verify(filename)
