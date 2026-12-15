# Resumable slide creation
Use deck_compose. Organize the narrative around one decision or finding per page. Identify evidence, units and audience. Store ordered titles and one six-digit accent in a new .deck.json. Continue using plan pointing to that checkpoint, pages containing just additions or replacements, and a new path each time. Page numbers start at 1. Preserve earlier checkpoints until delivery. For a short deck include titles and all pages in one call.
```json
{"path":"review.deck.json","titles":["Demand rose","Next review"],"pages":[{"slide":1,"text":"Units sold","chart":{"label":"Units","categories":["Jan","Feb"],"values":[12,18]},"source":"Sales ledger"}]}
```
```json
{"plan":"review.deck.json","path":"review.pptx","pages":[{"slide":2,"text":"Confirm next month's order.","notes":"Ask the buyer for timing."}],"requirements":{"slide_count":2,"pages":[{"slide":1,"chart":true},{"slide":2,"notes":true}]}}
```
Use either a native column chart or a rectangular table with header row on a page. Keep the chart explanation brief. Use notes for details. Never put private source paths in visible footers.
