# Chronos

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

The workbench is designed for cloud security analysts and incident responders. This audience is inferred from the documented investigation workflow and the workspace roles `analyst`, `investigator`, and `administrator`.

## Product Purpose

Chronos reconstructs historical AWS configuration from local CloudTrail and AWS Config evidence. Analysts inspect resource changes, related audit events, and the source records behind each finding. Investigators can assemble a versioned case and export a signed evidence bundle for offline verification.

## Operating Context

Observation time asks what the sources recorded at a point in time. Knowledge revision asks which evidence Chronos could use to answer at that revision. Late arrivals, gaps, conflicts, and unknown outcomes need their own visible states. Timestamps are shown in UTC.

## Capabilities and Constraints

The React workbench and CLI use the existing authenticated Go API. A local administrator manages workspace access. Original evidence and export bundles stay in the self-hosted environment. The bundled demo uses synthetic fixtures. The workbench must remain usable offline, including its fonts and icons.

## Product Principles

- Make the current observation and knowledge boundary visible wherever they change the answer.
- Keep a direct path from an interpretation to its supporting evidence.
- Use explicit language for uncertainty, conflicts, recording gaps, and verification status.
- Keep common review tasks easy to scan, operate by keyboard, and retry.
