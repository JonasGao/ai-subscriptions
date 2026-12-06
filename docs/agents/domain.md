# Domain Docs

This repo has one domain context. Engineering skills should use these documents while exploring the codebase.

## Before exploring

- Read `GLOSSARY.md` for the authoritative project vocabulary.
- Read relevant decisions in `docs/adr/`.
- Read `CONTEXT.md` when domain relationships or architecture background are relevant. It supplements the glossary and ADRs.

## File structure

The domain documentation uses a single-context layout:

- `GLOSSARY.md` contains domain terms.
- `CONTEXT.md` provides supplementary context and relationships.
- `docs/adr/` contains system-wide decisions.

## Use the glossary's vocabulary

Use terms as defined in `GLOSSARY.md`. When a term is absent, note the gap for domain modeling.

When a glossary term and supplementary context wording differ, use the glossary term. Read relevant ADRs for decisions, and surface any conflict between a proposed change and an existing ADR.
