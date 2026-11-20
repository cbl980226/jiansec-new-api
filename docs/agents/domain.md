# Domain docs

This repository uses a single-context layout.

## Before exploring the codebase

- Read the root `GLOSSARY.md` when it exists.
- Read ADRs in `docs/adr/` that concern the area being explored.
- If these files do not exist, proceed silently. Do not suggest or create placeholders.

## Layout and maintenance

- `GLOSSARY.md`: shared domain terms for the gateway, frontend, desktop wrapper, and independent Go modules.
- `docs/adr/NNNN-<decision>.md`: architecture decisions, numbered sequentially.

Use `domain-modeling` when a term or decision needs to be recorded. Record resolved concepts and decisions lazily. Creating a new ADR under `docs/` requires the user's explicit request, as stated in `AGENTS.md`.

## Vocabulary and decisions

Use glossary terms in issue titles, proposals, hypotheses, tests, and explanations. If a needed concept is absent, check the existing code and terminology before proposing a glossary entry.

If a proposal conflicts with an ADR, name the ADR, explain the conflict, and surface the decision for reconsideration rather than silently overriding it.
