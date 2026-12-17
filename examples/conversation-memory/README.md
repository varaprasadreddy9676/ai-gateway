# Conversation memory across fresh sessions (example for #51)

An append-only event log owned by the application, a derived compact state (pending, fulfilled, superseded, current preferences, unconfirmed suggestions) and a short brief for a fresh runner. Earlier turns are fetched by ID on demand. A correction or later preference supersedes without deleting; an inferred suggestion never becomes a commitment.

```sh
go test ./examples/conversation-memory/
```

The scenario is three staff over several weeks: one callback completed, a changed preferred contact time, an unconfirmed model suggestion, and a later correction. Incremental derivation (fold only the new events) is tested to equal a full derivation. Not shown: generating the events or answering from the brief with a model, reviewer effort, or cost against replaying the full transcript; no such numbers exist.
