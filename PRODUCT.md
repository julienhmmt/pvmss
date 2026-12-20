# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

- **Pool users** create and manage their own VMs without direct Proxmox access.
  They need a clear starting point, a way to connect and help when setup fails.
- **Administrators** decide which resources teams can use, enforce
  [limits](CONTEXT.md#policy-and-provisioning) and investigate problems across clusters.

## Product Purpose

PVMSS (Proxmox VM Self-Service) lets teams handle routine VM operations
without filing tickets. The server enforces ownership and policy on every request.
Design targets include creating a VM in under a minute and approving a node in two clicks.

## Positioning

Make the common path understandable without Proxmox expertise. Keep advanced
choices available when users need control over hardware or placement.

## Operating Context

One organization hosts the portal for its teams across one or more Proxmox
clusters. See [configuration](docs/configuration.md) for setup.

## Capabilities and Constraints

[Features and workflows](docs/FEATURES.md) defines supported operations and
what stays in Proxmox. PVMSS uses the Proxmox API and writes no files directly
on cluster nodes.

## Brand Commitments

Use plain, friendly language. Follow the [design system](DESIGN.md) for warm
surfaces and orange accents. Avoid decorative dashboards, generic card grids
and playful animation that distracts from work.

## Evidence on Hand

Use the running app and real screenshots. Treat usability targets as goals.
Do not invent benchmarks, testimonials or customer endorsements.

## Product Principles

1. **Show the task, hide the plumbing.** Offer profiles first. Reveal raw details on request.
2. **A friendly voice.** Explain what happened and what the user can do next.
3. **The same on every page.** Reuse terms, controls and loading patterns.
4. **Safety nets for destructive actions.** Name the affected resources and consequences before confirmation.
5. **Keyboard-first for power users.** Make shortcuts discoverable and every task keyboard accessible.

## Accessibility & Inclusion

Follow the [accessibility and localization rules](DESIGN.md#9-accessibility-and-localization).
