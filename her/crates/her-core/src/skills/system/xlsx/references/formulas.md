# Trace and verify
Record the workbook, sheet, cell or source row, date and unit. Use sheet_trace upstream for inputs and downstream for affected formulas. Use sheet_calc on proposed changes before editing assumptions. Preserve formulas. Keep dates and identifiers in their original types. Re-read dependent values and use sheet_check to detect stale caches, formula errors, cycles or unsupported calculations.
Example requirements for a verified output:
```json
{"strict_formulas":true,"cells":[{"cell":"Model!B3","source":"Model rows 1 and 2, net less tax","value":42,"formula":"=B1-B2"}]}
```
A declared source is a review trail. Verify it against the actual row. If a workbook needs Excel recalculation, describe the unresolved cells and keep the draft. Do not substitute constants for formula results.
