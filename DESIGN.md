---
name: Chronos
description: Visual and interaction design for the cloud forensics workbench.
---

# Chronos design system

Chronos pairs observation time and knowledge revision across the workbench. The Overview groups both with recorded accounts and highlights observation time in cobalt. Timeline uses the same cobalt to mark the selected observation, and Compare repeats the context for each side.

## Foundations

| Element | Design |
| --- | --- |
| Surfaces | White navigation and work panels on a cool, light canvas. The dark theme uses midnight blue with distinct work surfaces. Light mode is the initial theme and the workbench remembers a selected theme. |
| Accent | Vivid cobalt for primary actions, observation time, and the timeline cursor. Active navigation and selected data rows use a pale blue fill. The sign-in page pairs a midnight introduction with a focused form. |
| Status | Emerald for verified or successful results, amber for uncertainty, rose for failures, teal for audit records, and iris for recording and revision context. Timeline lanes have labels and use distinct marker shapes for audit and workspace activity. |
| Typography | Locally hosted Geist Variable for interface copy and IBM Plex Mono for UTC timestamps, identifiers, and JSON. Page headings are 32 px on desktop and 28 px on phones. Tabular numbers keep measurements aligned. |
| Rhythm | A 4 px base. Groups use 8–12 px gaps, work panels use 16 px insets, and page gutters adapt from 16 to 32 px. |
| Shape and depth | 5 px controls, 7 px working surfaces, and 8 px dialogs. Hairline dividers define the work areas. Dialogs add a scrim and elevation to distinguish the active task. |
| Icons | Lucide outlines at 16–18 px. Icon-only controls have a visible focus ring and an accessible name. |

The semantic tokens for both themes live in [styles.css](web/src/styles.css). The clock mark and fonts ship with the application.

## Layout and workflows

- The sidebar shows the active workspace above navigation and the signed-in account and role beside sign-out.
- Overview groups observation context and linked metrics in one panel. Recent imports and evidence coverage use ruled rows with directly linked records. The bundled demo shows its scenario beside evidence coverage.
- Timeline keeps observation and knowledge visible and groups range, account, resource, and search controls under an expandable filter row. A shaded label column anchors the lanes, and cluster counts draw where they have room. Events keeps its time range visible. Timeline and infrastructure pair records with an inspector on wide screens and scroll the inspector into view when a selection opens below the fold.
- Compare uses aligned Before and After forms and paired values. Evidence, Imports, Findings, Investigations, and Settings share the same form, ledger, inspector, and disclosure patterns. Original evidence opens at its details while the artifact list stays available further down the page.
- On phones and portrait tablets the navigation uses a focus-trapped drawer. Dense tables scroll within a named, keyboard-focusable region with shared column widths. Forms wrap into fewer columns and compare values stack when needed.
- Forms keep feedback beside the action. Pending actions keep their position and have progress copy. Error states offer a retry when the same operation can be reissued. Disclosures, selection, and status remain readable with reduced motion.
