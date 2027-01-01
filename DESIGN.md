---
name: PVMSS
description: Proxmox VM Self-Service portal - warm, human infrastructure management
colors:
  primary: "oklch(53% 0.155 51deg)"
  primary-solid: "oklch(56% 0.16 51deg)"
  primary-foreground: "oklch(98.5% 0.012 80deg)"
  primary-dark: "oklch(74% 0.165 53deg)"
  background: "#f7f6f4"
  foreground: "#1c1a19"
  card: "#ffffff"
  muted: "#f1eeeb"
  muted-foreground: "#5f5854"
  muted-foreground-subtle: "#6b645f"
  border: "#e8e4e0"
  border-subtle: "#f1eeeb"
  destructive: "oklch(57.7% 0.245 27.325deg)"
  success: "oklch(60% 0.13 150deg)"
  warning: "oklch(78% 0.14 88deg)"
  info: "oklch(58% 0.1 240deg)"
  sidebar: "#ffffff"
  background-dark: "#171615"
  card-dark: "#272421"
  popover-dark: "#35302c"
typography:
  heading:
    fontFamily: "'Archivo Variable', sans-serif"
    fontSize: "1.875rem"
    fontWeight: 600
    lineHeight: "2.25rem"
  title:
    fontFamily: "'Archivo Variable', sans-serif"
    fontSize: "1.5rem"
    fontWeight: 600
    lineHeight: "2rem"
  body:
    fontFamily: "'Archivo Variable', sans-serif"
    fontSize: "0.875rem"
    fontWeight: 400
    lineHeight: "1.25rem"
  label:
    fontFamily: "'Archivo Variable', sans-serif"
    fontSize: "0.875rem"
    fontWeight: 500
    lineHeight: "1.25rem"
  caption:
    fontFamily: "'Archivo Variable', sans-serif"
    fontSize: "0.6875rem"
    fontWeight: 500
    letterSpacing: "0.04em"
  mono:
    fontFamily: "ui-monospace, 'SF Mono', 'JetBrains Mono', Menlo, monospace"
    fontSize: "0.875rem"
    fontWeight: 400
    lineHeight: "1.25rem"
rounded:
  sm: "0.375rem"
  md: "0.4rem"
  lg: "0.5rem"
  control: "0.375rem"
  xl: "0.75rem"
spacing:
  content-max: "100rem"
  content-reading: "60rem"
  navbar-height: "3.5rem"
  sidebar-width: "236px"
components:
  button-primary:
    backgroundColor: "{colors.primary-solid}"
    textColor: "{colors.primary-foreground}"
    rounded: "{rounded.control}"
    padding: "0 1rem"
    height: "2.5rem"
  button-primary-hover:
    backgroundColor: "oklch(56% 0.16 51deg / 0.9)"
  button-secondary:
    backgroundColor: "{colors.card}"
    textColor: "{colors.foreground}"
    rounded: "{rounded.control}"
    padding: "0 1rem"
    height: "2.5rem"
  button-ghost:
    backgroundColor: "transparent"
    textColor: "{colors.muted-foreground}"
    rounded: "{rounded.control}"
    padding: "0 1rem"
    height: "2.5rem"
  button-destructive:
    backgroundColor: "{colors.destructive}"
    textColor: "oklch(98.5% 0.001 106.423deg)"
    rounded: "{rounded.control}"
    padding: "0 1rem"
    height: "2.5rem"
  input:
    backgroundColor: "{colors.background}"
    textColor: "{colors.foreground}"
    rounded: "{rounded.control}"
    padding: "0.5rem 0.75rem"
  card:
    backgroundColor: "{colors.card}"
    textColor: "{colors.foreground}"
    rounded: "{rounded.xl}"
    padding: "1.25rem"
---

# PVMSS design system

Use [app.css](web/src/app.css) for shipped token values and
[shared UI](web/src/lib/shared/ui) for components and icons. Update the
token summary above when changing those values. See [features and workflows](docs/FEATURES.md)
for routes, permissions and API behavior.

## 1. Color rules

Use theme tokens in components. Keep hex and OKLCH definitions in the
stylesheet. User-selected tag colors are stored data and can vary.

| Role | Token | Use |
| --- | --- | --- |
| Action | `--primary` | Links, focus indicators, meters and chart strokes. The accent lightens in dark mode. |
| Labeled action | `--primary-solid` and `--primary-foreground` | Primary buttons and identity tiles. Keep labels fully opaque in both themes. |
| Selection | `--ink` and `--ink-foreground` | Step indicators and selected badges beside actions. The pair inverts in dark mode. |
| Surfaces | `--background`, `--card`, `--muted` | Warm paper, cards and neutral hover or secondary fills. |
| Floating surfaces | `--popover` | Menus and tooltips. Hover rows use `--accent`. |
| Supporting text | `--muted-foreground`, `--muted-foreground-subtle` | Check captions on both the page and the card. Use the stronger token if contrast falls short. |

### Semantic

Use success, warning, destructive and info tokens for state. Pair each soft
background with its matching foreground and border. Include a label or icon
so color never carries the meaning alone. Use `--destructive` for error text,
icons and dots, and `--destructive-solid` for fills under a label. Keep brand orange in the 51° hue
family and reserve tinted brand backgrounds for public illustrations.

## 2. Typography

Self-host Archivo Variable through `@fontsource-variable/archivo`. Load fonts
and UI assets locally. Use the heading, title, body, label and caption styles
above. Reserve `.mono` for VMIDs, node names, UPIDs and resource values.
Use `.num` on numeric table columns for right-aligned tabular digits.

## 3. Shape and depth

Use `rounded-xl` for panels and `rounded-control` for controls. Give nested
panels smaller corners. Reserve full rounding for dots, meters and tags.
Use 1px warm borders and `--border-subtle` between rows.

Keep buttons flat at rest. Use `.shadow-card` for cards, `.shadow-raised`
for raised surfaces and `.shadow-overlay` for menus and dialogs.

Palette selection persists across light, dark and system modes. Light Braise uses warm paper,
Ardoise uses blue-gray, Encre uses violet on lilac, Boréal uses teal on mint and
Obsidienne uses graphite on white. Keep the brand orange on Braise, Ardoise and Obsidienne.

In light mode, use a dedicated field outline with at least 3:1 contrast against the page and card. Reserve lighter borders for separators.

In dark mode, lightness shows height: background, sidebar, card, then popover.
Keep each step lighter than the one below it. Keep borders opaque. Braise uses warm charcoal and the original orange.
Ardoise pairs blue-gray surfaces with the same brand orange. Encre pairs neutral surfaces
with lavender. Boréal uses mint on deep green and Obsidienne uses brand orange on black. Preserve status colors across palettes.

## 4. Motion

Keep workspace headers plain. Reserve `BrandPanel` for sign-in, setup, error
pages and public calls to action. Use `CinematicBackdrop` on public pages.
Inside the workspace, limit illustration and motion to the create-mode
chooser, provisioning progress, loading and interaction feedback.

Content must be visible without JavaScript animation or an intersection
observer. End keyframes in their resting state. Both reduced motion and
the footer's Stop motion control (`html[data-motion-off]`) skip reveals
and leave the completed illustration visible.

## 5. Layout

Use the [workspace shell](web/src/lib/features/chrome) with a sticky 3.5rem
header, a left navigation rail and one centered content column. The brand
links to the user's role-specific home. Search opens the command palette.
Use `PageHeader` for the page title.

- Use `max-w-collection` (100rem) for lists and `max-w-reading` (60rem)
  for forms and articles.
- The sidebar is 236px wide, 248px above 1500px and 204px below 1180px.
  Below 900px it becomes a drawer. Close it when returning to desktop.
  Above 900px the header button hides it and the content uses the full width;
  the choice is remembered per browser.
- Below 700px reduce content padding. Below 640px stack responsive tables.
  Below 370px hide navigation counts and OS marks.
- Give the active link `aria-current="page"` and the solid `--sidebar-accent`
  pair. Keep My machines active during creation and detail views.

Use segmented tabs for views inside cards and folder tabs for page sections.
Keep the folder rail and `.pv-tabpanel` as direct siblings without parent
spacing. A `space-y-*` utility breaks the 1px overlap. Space banners separately.

## 6. Screen priorities

| Screen | Priorities |
| --- | --- |
| 6.1 Dashboard | Quick actions, fleet status, allowance and machines needing attention. |
| 6.2 My machines | Sortable, filterable rows with explicit status and bulk actions. |
| 6.3 Create | Simple or detailed mode, live summary and validation. Use plain terms such as size and access. |
| 6.4 Machine detail | State, SSH or RDP and console first. Follow with configuration and activity. |
| 6.5 Activity | Recent actions, outcomes and links to affected machines. |
| 6.6 Help | Articles in the selected language and permitted audience. |
| 6.7 Account | Identity, preferences and supported sign-in options. |

Home and About use the public header and a focusable hero heading.
Keep decorative illustrations `aria-hidden`. Use sample names and shipped
capabilities. Avoid invented testimonials, benchmarks and usage figures.

## 7. Machine states and safety

- **Running** gets a success pill. Offer the console. Show a connection
  command only with a reported address. Never guess an address or claim
  readiness from a successful API response alone.
- **Stopped** gets a muted pill and a Start action. **Paused**, **provisioning**,
  **starting** and **stopping** get distinct labels on warning pills.
  **Failed** gets a destructive pill and a review action.
- Confirm graceful shutdown inline. Confirm force stop and reset for single
  and bulk actions. Name the affected machines and count before bulk actions.
- Preserve form values on recoverable errors and mode changes. Reject duplicate
  names. If submission has an uncertain outcome, check before retrying.

## 8. Components

| Need | Use |
| --- | --- |
| Actions | `Button` for commands and `ButtonLink` for navigation. Use primary for the main action, secondary or outline for alternatives, ghost or subtle for dense rows. Text buttons use accent text and underline on hover. Reserve destructive for destructive actions. |
| Forms | `FormSection` groups fields with a fieldset and legend. `FormField` associates labels, hints and errors. Use `TextField`, `DateTimeField` for a date with a time, native `Select`, `FilePicker` and native radio inputs in `RadioCard`. Show errors after blur or attempted submission. |
| Lists | Use `Toolbar` for filters and `SortButton` for sortable headers. Pair `.pv-table` with `.pv-responsive-table` and set `data-label` on each cell for mobile. |
| Status pills | Use `Pill` with a dot and a translated state label. Keep list and detail labels consistent. |
| OS marks | Use `OsMark` with the Proxmox OS family. Use the unknown glyph when unavailable. Never infer a distribution from the VM name. |
| Allowance | Label the source of the limit. Use a bounded `role="meter"` with min, max and current values only when a real maximum exists. |
| Dialogs | Use `Dialog` for focus trapping, Escape and focus restoration. Keep confirmation text specific to the action. |
| Loading and empty results | Match the loading skeleton to the content. Use `TableSkeleton` for tables and `EmptyState` with a next action for empty lists. |
| Feedback | Keep persistent problems inline. Use dismissible toasts for transient results, with `role="alert"` for errors and `role="status"` for success or info. |

## 9. Accessibility and localization

Target WCAG 2.1 AA. Check both themes, keyboard-only navigation, narrow
screens and reduced motion.

- Provide a skip link to `#main-content`. On navigation, reset scroll and
  focus `#page-heading` with `tabindex="-1"`.
- Keep the 2px `.pv-focus` ring visible. Remove its offset at clipped edges.
  Aim for at least 4.5:1 contrast for body text and 3:1 for large text and focus rings.
- Use semantic landmarks and controls. Announce asynchronous results,
  provisioning changes and console updates with appropriate live regions.
- Set `<html lang>` to the active locale. Edit Paraglide [messages](web/messages)
  in English, French, German and Italian. Allow for longer translations,
  wrap summary values and translate units such as GB/Go.
