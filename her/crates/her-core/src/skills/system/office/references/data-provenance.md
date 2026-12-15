# Evidence and arithmetic
Record a locator for each input and its meaning, date, unit, scope and status. Keep proposed, estimated, approved, received, cancelled and unknown distinct. A forecast remains conditional. Do not invent confidence intervals, causes, guarantees or owners. Omit superseded or internal details in public material, including negative references.
Compute from source values, using one calculation for each metric. Fill table and prose from that result. Check both against the same input fields using facts.calculations. Each calculation has a source locator, op, inputs, decimals and patterns. Use {} for the formatted result. Tab joins adjacent cells. Use units in text checks.
```json
{"calculations":[{"source":"log row 4, minutes after midnight","op":"elapsed_minutes","inputs":[1410,90,15],"patterns":["B\t{}\t","{} minutes"]}]}
```
Minutes use [start,end,pause] with one midnight wrap. Difference subtracts later arguments. Percent takes [part,whole], growth_percent takes [old,new]. Rate change in percentage points is the difference of two percentages. Recheck the source and rounding independently. The checker verifies supplied arithmetic and text, not whether the source was quoted correctly.
