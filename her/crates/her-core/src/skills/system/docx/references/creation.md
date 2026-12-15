# Compose in one request
Use native blocks. A title stands alone. Use heading levels 1–6. Supply cell values as display strings with the requested precision. Bold contains literal phrases from that paragraph. Example arguments:
```json
{"path":"brief.docx","blocks":[{"type":"title","text":"Release brief"},{"type":"heading","level":1,"text":"Scope"},{"type":"table","columns":["Region","Status"],"rows":[["East","Pending"]]},{"type":"heading","level":1,"text":"Action"},{"type":"paragraph","text":"Review at 16:00","bold":["16:00"]}],"footer":"Working draft","requirements":{"title":"Release brief","headings":["Scope","Action"],"table_only":"Scope","columns":["Region","Status"],"bold":["16:00"],"footer":"Working draft","max_pages":1}}
```
Use page_break only for requested breaks. If a section allows only a table, move interpretation and caveats into the following narrative. Preserve qualifications and avoid invented precision. Prefer a concise document over shrinking text to fit.
