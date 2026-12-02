# Architecture Decision Records

This registry lists every Architecture Decision Record (ADR) of Bootpilot. An ADR records an
important, long-lived decision together with its context and consequences, so that contributors can
see **why** something was built the way it was.

To add one, copy [`template.md`](template.md) to `docs/adr/NNNN-slug.md` (next free four-digit
number) and add a row to the table below in the same pull request.

## Rules

- **What:** one ADR per significant architecture, technology or operations decision. Not for
  trivia, formatting or obvious implementation details.
- **Numbering:** sequential `NNNN`, file name `NNNN-kebab-slug.md`. A number is never reused, not
  even for a superseded or rejected ADR.
- **Status:** `proposed` → `accepted` → (`superseded` | `deprecated`).
- **Lineage, maintained on both sides:** `Supersedes` / `Superseded by` (full replacement; the
  old ADR becomes `superseded`) and `Related`. When superseding, touch only the **header** of the
  old ADR; its context and decision are a historical record and are never rewritten.
- **Registry duty:** a new or re-statused ADR is entered in the table below immediately. An ADR
  that is not listed here counts as not existing.
- **Language:** English.

## Registry

| No. | Title | Status | Date |
|-----|-------|--------|------|
| [0001](0001-provider-architecture.md) | Provider architecture with a pure core | accepted | 2026-12-02 |
