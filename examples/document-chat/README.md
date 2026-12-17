# Chat across PDFs and spreadsheets (example for #50)

Answers "which fee applies on date D?" from a contract, a later amendment and a price sheet. Each document is extracted once per content digest (via the gateway's [document adapters](../../docs/DOCUMENT-ADAPTERS.md)), pages and cells stay addressable, unreadable pages are named, the controlling statement is the latest one effective on or before the date, and the price-sheet cell either corroborates it or is reported as a conflict. Amounts are integer cents.

```sh
go test ./examples/document-chat/
```

Failure examples in the tests: a date before any fee took effect is refused, and a price sheet that disagrees is an unresolved conflict. Changing one document re-extracts only that document.

Not shown: a model composing the answer, scanned-page OCR, spreadsheets with formulas, or any comparison arm from #47 (no numbers exist). The statement parser is deliberately narrow (`fee ... 0.00 ... effective YYYY-MM-DD`).
