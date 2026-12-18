---
name: alloy-documentation
description: Guides documentation changes in Alloy. Use when documenting prototypes, findings, architecture, or design research.
---

- Document meaningful findings, not every code change: bottlenecks, API decisions, and validated architecture.
- Keep prototype documentation in `docs/prototype/`.
- Write `docs/` as standalone public documentation. Explain what someone can do today, how it works, why it matters and how it connects to the vision. Include concrete scenarios, short examples and relevant commands or configuration. Keep proposed changes in the main document for their topic, with clearly marked sections and illustrative examples labeled as proposed.
- Package and directory READMEs guide practical use, setup and troubleshooting. The SDK reference records precise source-checked contracts. These pages complement the main docs. Repeating useful context and examples is fine; keep shared facts consistent. Link to more detail without making the reader follow a link to understand the basics.
- Keep active documentation fresh: reconcile it with current source and agreed direction; replace obsolete claims and sketches instead of appending corrective caveats.
- Keep edits within the existing documentation structure and the authoritative home for the topic. Do not add summaries or links to project/readme indexes merely because there is room; update indexes only when needed to repair navigation or when explicitly requested. Replace stale claims in context and preserve helpful explanations. Create a new document only for a distinct topic and link it from the relevant existing document.
- Rewrite sections into a coherent narrative when incremental edits make them feel patched together. Create a new document only when it has a distinct purpose; move unique useful material before removing a redundant one.
- Distinguish implemented behavior, agreed future direction, and unresolved proposals. Ask before choosing unclear product directions; never turn candidate mechanisms into architectural commitments.
- Review substantial pruning chunk by chunk with the user unless a broader cleanup is authorized. Keep distant proposals brief rather than designing speculative frameworks.
- Preserve archives/assets and historical research unless removal or revision is requested. Historical material may remain stale, but must not be presented as current guidance.
- Prefer Mermaid over ASCII diagrams. Show meaningful boundaries and flows, label future behavior, and validate diagrams with a Mermaid parser rather than checking fences alone.
- Use realistic examples that demonstrate Alloy's intended value; label invented APIs/configuration as illustrative and never imply they are supported.
- Repair incoming links, anchors, and indexes when moving/removing sections. Check formatting, local links, and structured examples before finishing.
- Report remaining contradictions or unreviewed chunks honestly; do not claim the entire documentation is reconciled after a partial review.
