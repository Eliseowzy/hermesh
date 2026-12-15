# From request to acceptance
Write requirements from the original request before composing. Keep them unchanged through checks and final save for the same task version. Include exact text only where the user requires it. For example, a one-page handover with the first section containing only a table uses:
```json
{"max_pages":1,"headings":["Handover","Actions"],"table_only":"Handover","columns":["Item","Owner"],"facts":{"required":["Pending approval"],"forbidden":["Internal only"]}}
```
Keep the section name in table_only identical to its first-level heading. For a deck use slide_count and pages. For spreadsheets use cells and strict_formulas. Unsupported promises stay on the review list. Do not represent an empty check list as full acceptance. Re-read the affected section in the exported result. On a conflict preserve the draft, refresh the source and compare before retrying.
