---
name: alloy-documentation
description: Guides documentation changes in Alloy. Use when documenting prototypes, findings, architecture, or design research.
---

- Document meaningful findings, not every code change: bottlenecks, API decisions, and validated architecture.
- Keep prototype documentation in `docs/prototype/`.
- Choose the home by the reader's question. “Why does this exist and how does it work?” belongs in `docs/`, with the vision, implementation, design choices and trade-offs. “How do I use it?” belongs in the owning package or directory `README.md`, including installation, configuration, practical examples, troubleshooting and safety precautions. Keep runnable workflows next to their code.
- Keep `docs/sdk.md` conceptual. `docs/sdk-reference/` owns source-checked public contracts: signatures, defaults, validation, errors and guarantees. Link to package guides for walkthroughs and to the relevant design document for implementation details.
- When updating a topic, inspect all three layers. Keep one authoritative explanation or example, preserve unique information and link to it from the others. Repeat only essential context or a safety warning needed at the point of use. Check that each page reads independently and that links still lead to the right kind of information.
- Keep current design and implementation in `docs/`, active plans and clearly labeled proposals in `docs/plans/`, and completed plans with completion evidence in `docs/archive/plans/`. When work ships, update the relevant design, usage and reference material before archiving its plan.
- Keep active documentation fresh: reconcile it with current source and agreed direction; replace obsolete claims and sketches instead of appending corrective caveats.
- Keep edits within the existing documentation structure and the authoritative home for the topic. Do not add summaries or links to project/readme indexes merely because there is room; update indexes only when needed to repair navigation or when explicitly requested. Prefer revising or removing stale/redundant material over scattering appended notes. Create a new document only for a distinct topic and link it from the relevant existing document.
- Rewrite sections into a coherent narrative when incremental edits make them feel patched together. Create a new document only when it has a distinct purpose; move unique useful material before removing a redundant one.
- Distinguish implemented behavior, agreed future direction, and unresolved proposals. Ask before choosing unclear product directions; never turn candidate mechanisms into architectural commitments.
- Review substantial pruning chunk by chunk with the user unless a broader cleanup is authorized. Keep distant proposals brief rather than designing speculative frameworks.
- Preserve archives/assets and historical research unless removal or revision is requested. Historical material may remain stale, but must not be presented as current guidance.
- Prefer Mermaid over ASCII diagrams. Show meaningful boundaries and flows, label future behavior, and validate diagrams with a Mermaid parser rather than checking fences alone.
- Use realistic examples that demonstrate Alloy's intended value; label invented APIs/configuration as illustrative and never imply they are supported.
- Repair incoming links, anchors, and indexes when moving/removing sections. Check formatting, local links, and structured examples before finishing.
- Report remaining contradictions or unreviewed chunks honestly; do not claim the entire documentation is reconciled after a partial review.
