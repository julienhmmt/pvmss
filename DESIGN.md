---
name: PVMSS
description: Proxmox VM Self-Service portal - warm, human infrastructure management
colors:
  primary: "oklch(53% 0.155 51deg)"
  primary-solid: "oklch(56% 0.16 51deg)"
  primary-foreground: "oklch(98.5% 0.012 80deg)"
  primary-dark: "oklch(72% 0.17 51deg)"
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
  background-dark: "oklch(17% 0.006 49deg)"
  card-dark: "oklch(21% 0.006 56deg)"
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

# Design System: PVMSS

## Overview

**Creative North Star: "The Competent Colleague"**

The interface should feel like a
competent colleague's desk: organized, warm, slightly informal, never clinical.
The warm paper background and orange accent are the signature - they distinguish
PVMSS from every cold, gray infrastructure dashboard. A colleague is also
dependable, so the interface stays consistent from page to page.

The system is restrained: one accent color (orange), warm neutral surfaces, and
semantic colors used only for state (success, warning, destructive, info).
Density is welcome when it serves the task - tables, admin forms, policy
fields - but decoration is not.

This system explicitly rejects generic SaaS aesthetics: no indigo gradients, no
glassmorphism, no hero-metric templates, no identical card grids. It also rejects
cluttered enterprise dashboards with excessive panels and gauges. Inside the
workspace, the warmth comes mostly from the palette and microcopy. The two
public pages (home and about) tell the product's story to someone who has not
signed in yet, and may use scroll-in motion and small product illustrations
(see **6.7 Public pages**). The login's cinematic brand surface and the create
mode gate's ambient line work are the narrow exceptions (see **Cinematic
surface** below).

**Cinematic surface.** The sign-in brand panel (`BrandPanel`: orange
`primary-solid`, radial glow, masked dot grid, a line-art scene with slow
packet / float / pulse motion) carries the product's threshold moments. Use it
in full on screens a user meets before or outside the workspace: `/login`,
`/admin/login`, `/setup`, error and 404 pages, and the public closing calls to
action. The lighter echo (`CinematicBackdrop`: the same glow and dot grid
toned down on a normal card, so every control keeps its usual tokens) belongs
to the public pages only: the home hero and selected about cards. Workspace
and admin page headers are bare, the VM detail header is bare, and the
first-run empty state earns presence through structure rather than a glow.
Two narrow motion echoes may still appear in the workspace: the provisioning
card's `CinematicFlow`, and a fast `CinematicLine` at the top of loading
skeletons (`TableSkeleton`, the VM detail skeleton). The `/vms/create` mode
chooser is the one workspace-page exception (`ModeChooserBackdrop`): a
line-art computer sends a request along a cable to a rack, the request
disappears, and a small VM lights up in a slot. The story sits at 35% opacity
behind the gate, uses no radial corner glow, and fades into the paper before
the cards. It disappears as soon as the simple or detailed wizard opens.
Otherwise the echo stays out of tables, forms, cards inside a page and the
other empty states. The shared motion classes live in `app.css` as
`pv-cinematic-*`; the mode chooser owns its 11-second story timing. Motion
stops under `prefers-reduced-motion` and under the footer's "Stop motion"
link (`html[data-motion-off]`), which also skips scroll-in reveals. In both
cases the moving request is hidden and the finished VM remains visible.

**Application direction (chosen concept: "Calm workspace"):** the signed-in app
is a single, quiet workspace - a fixed sidebar, a sidebar that also holds search and notifications, and one
roomy content column. The dashboard is the landing page - a calm home of
quick actions, fleet status and allowance, not a metrics grid. Creation is a
single-page form with a live summary rail. The machine
detail page is connection-first: state, SSH, and the browser console lead;
configuration and activity follow. The user never has to understand Proxmox to
get a usable machine.

**Key Characteristics:**

- Warm paper background (#f7f6f4) with white card surfaces
- Single orange accent family (51deg; 53% light accent, 56% solid fill) used sparingly
- OKLCH color space for all semantic colors with soft background variants
- Archivo Variable as the sole typeface (headings, body, labels, data)
- 12px surface radius (0.75rem) with 6px control radius (0.375rem)
- Two-layer soft card shadows, not hard drop shadows
- Responsive tables that collapse to stacked cards on mobile
- Reduced-motion support on all animations
- Dark mode with warm near-black ground (not pure black)

## Colors

A warm, low-chroma neutral foundation with a single orange accent. Semantic
colors carry state, not decoration.

### Primary

- **Blaze Orange** (`oklch(53% 0.155 51deg)`): the light-theme accent. Links,
  focus rings, status dots, meters and chart strokes. Used on <=10% of any
  screen. Deepened from the original 66% lightness so accent text clears AA on
  the paper ground (about 5.17:1) and on the public pages' translucent brand
  accents; at 66% it sat at 3.09:1 on paper.
- **Blaze Orange Solid** (`oklch(56% 0.16 51deg)`): the fill under a label -
  primary buttons, the sidebar's current item, the Linux OS tile and other
  action or identity chips. Active folder tabs deliberately do not use it.
  Deliberately _not_ the same token as the accent, because the two roles want
  opposite things in dark mode: a fill needs to be dark enough for a white
  label (4.72:1, over the 4.5:1 AA floor), an accent needs to be light enough
  to read against a near-black ground. One token cannot be both, so this one
  is fixed across themes and the accent moves instead. Warm-white copy on the
  fill is never alpha-reduced: even 90% opacity drops below AA for normal
  text, so hierarchy on orange comes from size and weight, not transparency.
  A translucent warm-white fill under that copy is the same failure in the
  other direction because it lightens the orange ground; label-bearing chips
  on orange stay outline-only or use a fill that keeps AA.
- **Blaze Orange Dark** (`oklch(72% 0.17 51deg)`): the dark mode _accent_ only -
  lifted for contrast against the dark ground (over 7:1). The solid fill stays
  `oklch(56% 0.16 51deg)` in dark mode, so a primary button is the same button
  in both themes, still reading as a control at about 3.6:1 against a dark card.

### Neutral

- **Warm Paper** (#f7f6f4): App background. The signature warmth - never use pure
  white or gray-50 here.
- **Card White** (#ffffff): Card and popover surfaces. Slightly lifted from the
  paper ground.
- **Warm Muted** (#f1eeeb): Muted backgrounds, secondary surfaces, accent
  backgrounds, table header bands.
- **Ink** (#1c1a19): Primary text (`--foreground`). Near-black with warm
  undertone - never use #000.
- **State Ink** (`--ink`): the selected-state fill used by badges and step
  indicators, `oklch(25% 0.012 52deg)` with `oklch(95% 0.008 80deg)` text in
  light mode. In dark mode the pair inverts: `oklch(88% 0.012 80deg)` with
  `oklch(25% 0.012 52deg)` text. It is separate from `--foreground` because
  the dark-mode fill must invert while body text does not.
- **Muted Ink** (#5f5854): Secondary text, labels, hints.
- **Subtle Ink** (#6b645f): Tertiary text, placeholders, metadata. Keeps a
  visible step below Muted Ink while still clearing AA on the paper ground
  (5.38:1) - it carries real text, not just borders.
- **Warm Border** (#e8e4e0): Borders, dividers, input borders. Subtle but
  visible. **Border Subtle** (#f1eeeb) is the hairline between table rows.

### Semantic

- **Destructive** (`oklch(57.7% 0.245 27.325deg)`): Delete actions, error
  states, invalid fields.
- **Success** (`oklch(60% 0.13 150deg)`): Positive confirmations, running status,
  completed tasks.
- **Warning** (`oklch(78% 0.14 88deg)`): Caution states, TLS insecure, capacity
  warnings.
- **Info** (`oklch(58% 0.1 240deg)`): Informational toasts, info banners.

Each semantic color has a soft variant (background), soft-foreground, and
soft-border for use in banners, badges, and soft-state surfaces.

### Dark Mode

Warm near-black ground (`oklch(17% 0.006 49deg)`), lifted card surfaces
(`oklch(21% 0.006 56deg)`), and a lifted orange _accent_. Never use pure black
(#000) or cool gray for dark mode backgrounds.

Only the accent is lifted. The solid fill (Blaze Orange Solid) is the same
`oklch(56% 0.16 51deg)` as light mode, so primary buttons keep their warm-white
label rather than flipping to dark ink - the label colour is a property of the
button, not of the theme.

### Color Rules

**The Three-Role Rule.** Every color on screen answers one of three roles,
and the role decides the color - never the other way round:

- **Orange means action or identity.** Primary buttons, links, focus rings,
  the sidebar's current item, the OS tile. Orange is spent only where it
  means something.
- **Ink means state.** Strong selected-state fills that sit next to orange
  actions (badges, step indicators) wear warm near-black (the `--ink`
  tokens) so a state indicator can never be confused with a clickable
  orange action. In dark mode the ink pair inverts: light warm fill, dark
  label, same visual weight. The folder tab is the exception that proves
  the rule: it marks selection through structure (the merge) plus a thin
  orange edge, because a fill cannot merge into a panel of a different
  color.
- **Warm neutral means everything else.** Hovers, muted fills, secondary
  surfaces, supporting backgrounds. When in doubt, neutral.

**The Hue Discipline Rule.** Every brand orange in the app stays in the 51deg
hue family. Inside the workspace, pale versions of the brand orange have no role
to fill - the retired 44deg tints read as peach/salmon precisely because they
were a different color, not a lighter orange. If a workspace surface seems to
need a pale orange fill, the real answer is almost always neutral or ink. The
public home/about illustrations and threshold pages may use translucent
primary accents as part of the cinematic brand system; those accents are not
a reusable workspace tint. User-picked tag colors are categorical data, not
brand orange, and are exempt for the same reason semantic colors are.

**The Warm Neutral Rule.** All neutrals are warm-tinted (hue 49-56deg in OKLCH).
Never use pure gray, cool gray, or #000/#fff for surfaces or text.

## Typography

**Display Font:** Archivo Variable (sans-serif)
**Body Font:** Archivo Variable (sans-serif)
**Mono Font:** ui-monospace, SF Mono, JetBrains Mono, Menlo

**Character:** One family for everything. Archivo Variable is a workhorse sans
with enough personality to avoid feeling generic. No display/body pairing -
product UI doesn't need it. The mono font is reserved for technical values
(VMIDs, node names, sizes, UPIDs) and uses tabular numbers.

### Hierarchy

- **Heading** (600, 1.875rem / 2.25rem line-height): Page titles, admin section
  headers.
- **Panel Title** (600, 1.25rem / 1.75rem line-height, tight tracking): Bare
  (non-`Card`) admin panel headers - one `<h2>` per panel, stacked directly on
  the page (AuditRetentionPanel, AuditLogPanel, ExportPanel, ImportPanel). De
  facto standard already; named here so it stops reading as an off-scale
  one-off.
- **Title** (600, 1.5rem / 2rem line-height): Card titles, dialog titles,
  section headers.
- **Dialog Title** (600, 1.125rem / 1.75rem line-height): The heading inside a
  `Dialog` - smaller than `Title` because a dialog's own chrome (backdrop,
  close affordance, max-width) already sets it apart from the page; used as-is
  across ~20 dialogs (DeleteVmDialog, AddDiskDialog, ClusterFormDialog,
  ShortcutsDialog, ConfirmDialog, and others).
- **Body** (400, 0.875rem / 1.25rem line-height): Default text, table cells,
  form values.
- **Label** (500, 0.875rem / 1.25rem line-height): Form labels, nav items,
  button text.
- **Caption** (500, 0.6875rem, 0.04em tracking, uppercase): Eyebrows, count
  chips, table column headers.
- **Eyebrow** (600, 0.6875rem, 0.08em tracking, uppercase): Section kickers,
  `dt` labels, sidebar group titles, stat labels. Use the `eyebrow` utility
  and set the color at the call site (`text-muted-foreground`,
  `text-muted-foreground-subtle` or `text-primary`).
- **Mono** (400, 0.875rem, tabular numbers): Technical values, code, JSON
  previews.

`Card.svelte`'s own `title` prop renders smaller still (`text-sm font-semibold`),
a banded header sitting flush against the card's border, not a peer of the tiers
above. No panel in the app has adopted it yet; don't reach for it as a
substitute for **Panel Title** on a component that isn't already a `Card`.

The public pages (home, about - see **6.7**) sit outside this scale on
purpose: a hero `h1` at `text-4xl` rising to `text-5xl`/`text-6xl` on wide
screens, section headers at `text-3xl`, card titles at `text-base`/`text-lg`.

### Type Rules

**The One Family Rule.** Archivo Variable carries headings, body, labels, and
data. No display fonts in UI labels, buttons, or data. The only exception is
the mono font for technical values.

**The Tabular Numbers Rule.** Use the `.mono` class (or `font-mono` token) for
VMIDs, node names, disk sizes, memory values, and UPIDs. It enables
`font-feature-settings: "tnum" 1` for aligned numeric columns.

## Layout

The signed-in application is a **single quiet workspace**, not a dashboard. The
chosen concept ("Calm workspace") fixes three structural decisions:

1. **Sidebar-first navigation.** A fixed left rail carries the brand, primary
   navigation, a reassurance note, preferences, and the account link. It never
   collapses into a hamburger on desktop; it reflows to a top bar only on
   narrow viewports. The brand is the way home: it links the admin dashboard
   for admins, the user dashboard for pool users.
2. **The dashboard is the landing page.** A calm home - quick actions, the
   fleet's status breakdown, the allowance meter - never a metrics grid, no
   hero tiles; the heading stays bare. A signed-in user lands there and acts;
   the machine list is one click away.
3. **One roomy content column.** The page header (`PageHeader`) names the current
   location; below it, the content column holds one task at a time.

### Layout grid

```text
┌─────────┬──────────────────────────────────────────┐
│ sidebar │                                          │
│ + search│                                          │
│  236px  │                                          │
│ fixed   │ main content  (max 100rem, centered)      │
│         │                                          │
│         ├──────────────────────────────────────────┤
│         │ page footer  (tagline + context)          │
└─────────┴──────────────────────────────────────────┘
```

- **Sidebar:** 236px fixed (248px above 1500px, 204px below 1180px). White
  surface, sticky, full viewport height. Right border separates it from the
  page.
- **Context header:** 66px tall, translucent over the page. Shows
  `Workspace / <current screen>` on the left and a private-workspace marker on
  the right. Hidden below 700px.
- **Main content:** capped at `content-max` (100rem, `max-w-collection`),
  centered, `padding: 44px 44px 20px`. Collection screens (machine list,
  nodes, activity, admin) fill that width. Form and reading screens (create a
  machine, profile) cap themselves at `content-reading` (60rem,
  `max-w-reading`). Each screen owns its own internal layout; the shell does
  not impose a grid.
- **Page footer:** thin, two-line - tagline left, context label right.

### Sidebar anatomy (top to bottom)

1. **Brand** - the PVMSS mark (orange rounded square with the "P" glyph) and
   wordmark, with a one-line caption ("Your own space to build.").
2. **Workspace label** - a faint, tracked, uppercase label ("PERSONAL
   WORKSPACE") that names the section below it.
3. **Primary navigation** - three items, each a rounded link with an icon and a
   count chip:
   - **My machines** (icon: machines) - count of non-failed machines. Active
     when the current screen is `machines`, `create`, or `detail`.
   - **Activity** (icon: clock) - count of in-flight operations (provisioning,
     starting, stopping) when > 0, rendered in the accent color.
   - **Help & guides** (icon: help).
4. **Sidebar bottom** - pinned to the bottom:
   - A short reassurance note ("Approved by your team. Ready for your next
     idea.") with a shield icon.
   - Preferences row: theme control (light / dark / system, a three-icon
     segmented group; system follows the OS) and language button (EN/FR/DE/IT with
     a chevron).
   - Account link: avatar initials, name, "Personal account" subtitle, and a
     trailing chevron.

### Responsive collapse

- **Below 900px:** the sidebar becomes a drawer, opened from the header's menu
  button. The workspace label and reassurance note hide.
- **Below 700px:** the bar wraps to two rows - brand + preferences on row one,
  full-width navigation on row two. Content padding
  shrinks to `28px 20px`.
- **Below 640px:** `.pv-responsive-table` turns every data table into stacked
  label/value cards.
- **Below 370px:** nav count chips and OS marks hide to preserve room.

### Navigation semantics

- The active nav item uses `aria-current="page"` and the solid orange
  `--sidebar-accent` fill with the warm-white `--sidebar-accent-foreground`
  label, icon and count. Non-selected hover stays warm neutral.
- `create` and `detail` are not separate nav items - they are states of "My
  machines" and highlight that item.
- Navigation is client-side; the page heading receives focus on screen change
  (`#page-heading`, `tabindex="-1"`) and the scroll position resets to top.

### Production mapping

| Prototype element     | Production component                         |
| --------------------- | -------------------------------------------- |
| Sidebar shell         | `web/src/lib/features/chrome/Sidebar.svelte` |
| Brand mark + wordmark | `web/src/lib/shared/ui/Logo.svelte`          |
| Primary nav items     | `sidebar-navigation.svelte.ts`               |
| Theme toggle          | `chrome/ThemeToggle.svelte`                  |
| Language switcher     | `chrome/LanguageSwitcher.svelte`             |
| Context header        | `chrome/AppHeader.svelte` (slimmed)          |
| Account link          | new - fold into `Sidebar.svelte` bottom slot |

## Elevation & Depth

The system uses a hybrid approach: tonal layering for most surfaces, soft
shadows for cards and dialogs.

### Shadow Vocabulary

Three steps, no more. Each is a token (`--elev-rest`, `--elev-raised`,
`--elev-overlay`) defined once per theme, so light and dark cannot drift:

- **`.shadow-card`** (`--elev-rest`): the resting step. Cards, tiles, panels.
- **`.shadow-raised`** (`--elev-raised`): hover on an interactive card, and the
  bulk-action bar. Reserved for "this element is lifting toward you".
- **`.shadow-overlay`** (`--elev-overlay`): dialogs, popovers, toasts - anything
  floating over the page.

Dark mode redefines the same three tokens with higher opacity to compensate for
the dark ground.

### Depth Rules

**The Flat-By-Default Rule.** Surfaces are flat at rest. Shadows appear only on
cards, dialogs, and elevated elements. Never add shadows to buttons, inputs, or
nav items.

## Shapes

Two radius values carry the whole system, and the split is deliberate:

- **Cards and panels** use the surface radius (0.75rem, `--radius-xl` /
  `rounded-xl`) - `Card`, `PageHeader`, `Dialog`, `TableCard`, `Alert`,
  toasts and menus all share it.
- **Every interactive control** - button, input, select, icon button, tab,
  radio card, chip - uses the single control radius (0.375rem,
  `--radius-control`, utility `rounded-control`). A button next to a field then
  reads as one control set rather than two different materials.

Elements nested inside a surface keep smaller radii - `rounded-lg` for
bordered inner panels and icon tiles, `rounded-md` for code blocks - so a
nested corner never matches its parent. Full radius (`rounded-full`) is
reserved for non-rectangular shapes: status dots, meters, tag chips. There
is no pill-radius button. Borders are always 1px and always warm
(`--border`, or `--border-subtle` for internal hairlines); there are no
thick borders and no colored side-stripes. The remaining `--radius-*` steps
exist in the token layer for legacy Tailwind scale names only - do not
reach for them without a reason.

### Shape Rules

**The Two-Radius Rule.** Surfaces get 0.75rem, controls get 0.375rem.
Introducing a third radius for a one-off is drift.

## Components

The feel is **quiet and dependable**: controls are flat at rest, states carry
the feedback, and every variant maps to intent rather than to colour.

### Buttons

- **Shape:** `--radius-control` (0.375rem) - the same radius as inputs, so a
  button next to a field reads as one control set. inline-flex, items-center,
  gap-2, fixed heights (sm 2rem / md 2.5rem / lg 2.75rem, plus square `icon`
  and `icon-sm` sizes) so a row of mixed controls aligns without hand-tuning.
- **Primary:** Blaze Orange Solid background, near-white foreground, in both
  themes. Hover: softened fill (`bg-primary-solid/90`). Focus: 2px ring offset
  by 2px background. Loading: spinner icon + disabled state.
- **Secondary:** Card background with a 1px border. Hover: border darkens,
  muted fill.
- **Outline:** Transparent with a 1px border - the quieter bordered form on
  tinted grounds.
- **Ghost:** Transparent background, muted-foreground text. Hover: muted
  background.
- **Subtle:** Filled neutral, no border - for dense rows where a border grid
  would be noisy.
- **Destructive:** Destructive background, white foreground. Used for delete and
  revoke actions.
- **Warning:** Warning background, dark ink foreground - caution without
  destruction, used for the inline graceful-shutdown confirm.
- **Text button:** Accent-colored, underline on hover, used for low-emphasis
  in-content links ("Open the guide", "Clear filters").
- **Press:** every variant translates down 1px on `:active`. Depth comes from
  that, never from a resting shadow (see the flat-by-default rule).

Never hand-roll a button. `Button.svelte` and `ButtonLink.svelte` are the same
component in two semantics - which one a call site needs is a semantics decision
(does it navigate?), never a visual one.

### Inputs / Fields

- **Style:** 1px solid warm border, warm paper background, 0.375rem radius,
  0.5rem 0.75rem padding. Applied via `.pv-input` class.
- **Focus:** Border shifts to ring color, 2px box-shadow ring offset by 2px
  background. Matches Button focus ring.
- **Hover:** the border darkens to `--muted-foreground-subtle` before the field
  is clicked, so a form reads as a set of controls, not a set of outlines.
- **Invalid:** Border shifts to destructive, focus ring matches.
- **Disabled:** 50% opacity, not-allowed cursor.
- **File picker:** `FilePicker.svelte` (shared/ui): a primary-styled label
  wrapping a hidden native file input, followed by the chosen file name or a
  placeholder. Used by every JSON/DB import surface.
- **Select:** Native select with `.pv-select` (appearance: none, custom chevron
  icon).

### Radio cards (offering / size selectors)

The creation form uses **radio cards** - full-width `<label>` wrappers around a
visually-hidden radio input. This is the pattern for any "choose one of N
prepared options" control.

- **Rest:** 1px warm border, card surface, 6px radius.
- **Selected:** accent border, card surface, soft card shadow, radio indicator
  fills with accent. No pale orange wash - the selection is structural.
- **Focus:** `:focus-within` draws a 3px focus ring offset 3px (so keyboard
  focus on the hidden radio is visible on the card).
- **Hover (not selected):** border darkens toward the foreground.

### Cards / Containers

- **Corner Style:** Radius xl (0.75rem)
- **Background:** Card White (#ffffff) in light, `oklch(21% 0.006 56deg)` in dark
- **Shadow Strategy:** `.shadow-card` - two-layer soft, warm-tinted
- **Border:** 1px solid warm border
- **Internal Padding:** `p-5` (1.25rem) default, `p-4` (1rem) compact, `p-6`
  (1.5rem) roomy; `none` lets tables and lists sit flush.

### Navigation

- **Sidebar:** 236px fixed width, white background, sticky. Nav items:
  rounded-lg, px-3 py-1.5, text-sm font-medium. Active: solid sidebar-accent
  fill + aria-current. Admin groups: collapsible with chevron rotation.
- **Header:** Sticky, 3.5rem height, translucent. Contains: menu button
  (mobile), docs link, activity button with badge, language switcher, theme
  toggle.
- **Tabs:** `Tabs.svelte` - `segmented` for a small closed set of views
  inside a card, `folder` for page-level section navigation (VM detail,
  admin node detail). The active folder tab wears the panel surface and
  covers the rail so tab and card read as one open folder; a 2px orange
  top edge is the active signature - structure does the work, orange signs
  it. Inactive tabs are muted with a neutral hover. Folder panels carry
  `.pv-tabpanel`, which pulls the panel 1px under the rail and squares the
  first rounded child's top corners. The rail and its panels must stay
  direct siblings in an unspaced container: a `space-y-*` on the shared
  parent out-specifies the -1px pull and reopens the gap. Give banners or
  alerts above the rail their own margin (`mb-4`) instead.

### Tables

Two classes, applied together: `.pv-table` owns the look, `.pv-responsive-table`
owns the mobile collapse. Cells carry no spacing utilities of their own - that
is what let admin tables drift away from the VM list.

The machine list is the exception: it is a custom grid of `<ul>` rows, not a
table, because a row is an identity block rather than a set of cells. It
borrows the vocabulary (uppercase tracked header, tabular `.num` figures) but
not the markup, so "one table pattern" describes every table in the app except
the machine list.

- **Header:** sticky band on `--muted`, 11px uppercase with 0.04em tracking, a
  hairline under it.
- **Rows:** 0.75rem/1rem cells, a `--border-subtle` rule between them, a muted
  hover fill plus a 2px accent rail inset on the first cell.
- **Figures:** `.num` on a `<th>`/`<td>` gives tabular mono digits, right
  aligned, so VMIDs, core counts and sizes line up down the column. Headers
  stay in the sans face; only cells go mono.
- **Mobile:** collapses to stacked cards with label/value pairs driven by the
  `data-label` attribute on each `<td>`; the desktop cell metrics are handed
  back to the card layout below 640px.
- **Sort indicators:** `SortButton.svelte` - an arrow whose space is reserved
  permanently, so the column never reflows when the direction changes. Inactive
  columns reveal a faint arrow on hover.

### Forms

- **`FormField`** owns the label, hint, error and the aria wiring. Mark the
  rarer side of requiredness: `required` prints the asterisk, `optional` prints
  a muted tag. Using both in one form is the mistake this makes visible.
- **`FormSection`** groups fields under a real `<fieldset>`/`<legend>`, with an
  optional step number for wizards and a `panel` variant for advanced or
  secondary settings. Any form past about six controls needs chapters.
- **`Toolbar`** is the filter row above a list: search (capped at ~22rem),
  filters, then `meta` and `actions` pushed right.

### Dialogs

- **Container:** `Dialog.svelte` - backdrop blur, centered card, focus trap,
  escape to close, focus restoration.
- **Max width:** `max-w-lg` default, `max-w-2xl` for wide forms.
- **Animation:** 160ms ease-out fade-in.
- **Vertical rhythm:** `Dialog.svelte` owns no spacing below its own title -
  each caller hand-rolls the gap after its `<h2>`, and three different values
  (`mb-2`, `mb-3`, `mb-4`) had accumulated for the same "title → body" gap
  across ~20 dialogs with no reason to differ. **Title → body is `mb-4`/`mt-4`
  (1rem)**, the same step as the gap between two form fields - a dialog's title
  and its content are read as one continuous block, not two separate sections.
  Where a dialog interposes a supporting hint line between the title and its
  form (`TemplateEditForm`, `NodeCapacityForm`), the hint itself sits at `mt-2`
  (0.5rem, title → hint is the tighter "same idea" gap) and the form below it
  opens a real section at `mt-6` (1.5rem).

### Toasts

- **Position:** Fixed bottom-right (desktop), fixed bottom-full-width (mobile).
- **Variants:** Success (success-soft), Error (destructive-soft), Info
  (info-soft).
- **Auto-dismiss:** 5 seconds, manual dismiss button.
- **ARIA:** `role="alert"` for errors, `role="status"` for success/info.

### Skeletons

- **Style:** `.skeleton` - muted background, pulse animation, reduced-motion
  safe.
- **TableSkeleton:** Configurable rows/columns, matches real table structure.

### Empty States

- **Style:** `EmptyState.svelte` - icon in a tinted disc, title, description,
  optional action snippet. `tone="error"` swaps the disc to the destructive
  triple for unreachable-cluster states.
- **Character:** Teaching, not scolding. "Create your first VM" not "No VMs
  found."

### Status pills

A dot + label pill used on the machine list and detail. Tones map to the
semantic soft variants (running → success-soft, provisioning/starting/stopping/
partial → warning-soft, failed → error-soft, stopped → muted). The dot is
`currentColor`, 5px, so the pill reads as one colored unit.

### OS marks

A rounded tile (38×42px on the list, 53×58px on detail) naming the guest's OS
family, drawn as a glyph rather than a logo: a shell prompt for Linux, a window
frame for Windows, a dash for unknown.

The family comes from Proxmox's `ostype`, which reports a **kernel family, not
a distribution** - `l26` is any Linux 2.6+ guest, `win11` any modern Windows.
That is the finest distinction the data carries, so the mark claims nothing
finer: there is no Ubuntu-vs-Debian anchor to be had, and the tile says
"unknown" rather than guessing. Tones: Linux → solid
primary orange with a white glyph (the machine's identity anchor, echoing the
primary actions), Windows → success, unknown → muted. The glyph differs per family, so the family is never carried
by colour alone.

An earlier version showed two letters of the machine's _name_ on a hash-derived
tone. It looked like a recognition anchor and encoded nothing; do not
reintroduce a name-derived mark.

### Allowance meter

A 5-segment bar (`role="meter"`, `aria-valuenow/min/max`) with filled segments
in the accent color. Used in the machine-list footer and the creation summary.
The label always names the source ("Set by your administrator").

## Do's and Don'ts

### Do

- **Do** use the warm paper background (#f7f6f4) for the app background and
  white (#ffffff) for card surfaces.
- **Do** use Blaze Orange sparingly - primary buttons, active nav, focus rings,
  links only.
- **Do** use OKLCH for all semantic colors with soft variants for backgrounds.
- **Do** use Archivo Variable for all text. Use the mono font only for
  technical values.
- **Do** use `.pv-input` and `.pv-select` classes on all form controls for
  consistent styling.
- **Do** use `.shadow-card` / `.shadow-raised` / `.shadow-overlay` for
  elevation, and `.pv-table .pv-responsive-table` for data tables.
- **Do** use `Button` / `ButtonLink`, `TextField`, `Select`, `FormField`,
  `FormSection`, `Toolbar`, `Pill`, `StatCard` and `EmptyState` instead of
  re-styling their markup by hand.
- **Do** use `Dialog.svelte` for all modal dialogs - it has focus trap, escape
  handling, and focus restoration.
- **Do** use skeleton loading states, not spinners in the middle of content.
- **Do** use teaching empty states with actionable next steps.
- **Do** respect `prefers-reduced-motion` on all animations.
- **Do** make the dashboard the signed-in landing page - a calm one: quick
  actions, fleet status, allowance; never a metrics grid.
- **Do** put connection instructions (SSH + console) first on the detail page.
- **Do** distinguish running, provisioning, failed, partial, and
  no-address states explicitly.
- **Do** make every collection sortable and filterable to what needs
  attention. A list whose job is "find the machine that needs you" and has no
  sort is a list you scan by hand.
- **Do** preserve entered form values across recoverable errors.

### Don't

- **Don't** use pure black (#000) or pure white (#fff) for surfaces or text.
  Use warm-tinted neutrals.
- **Don't** use indigo, violet, or blue gradients. This is not a generic SaaS
  template.
- **Don't** use glassmorphism, backdrop-blur on cards, or decorative shadows.
- **Don't** use border-left or border-right greater than 1px as a colored
  accent stripe.
- **Don't** use gradient text (background-clip: text with a gradient).
- **Don't** use display fonts in UI labels, buttons, or data.
- **Don't** use spinners inside content areas. Use skeleton states instead.
- **Don't** use hand-rolled modal divs (`fixed inset-0 z-50`) instead of
  `Dialog.svelte`.
- **Don't** use identical card grids with icon + heading + text repeated
  endlessly. When a list of features must be cards, give the set one
  metaphor (the home page's rack blades) rather than a bare grid.
- **Don't** add decorative motion that doesn't convey state inside the
  workspace. Motion is for feedback, not choreography. The public pages are
  the only exception, under the rules of **6.7**.
- **Don't** expose raw Proxmox terminology (node, storage, bridge, ISO) in the
  beginner path unless necessary. Use "starting point", "size", "access".
- **Don't** claim a machine is "ready" unless connection data actually exists.
- **Don't** guess an address. Show "address not available yet" and point to the
  console.
- **Don't** derive a row's identity from the machine's name. A name-hashed
  mark or tone looks like a recognition anchor and encodes nothing; anchor on
  real data (OS family, cluster) or say "unknown".
- **Don't** let a bulk destructive action be looser than its single-item
  equivalent. If one machine confirms, N machines confirm.
- **Don't** let a user create a duplicate of a `partial` machine. Surface the
  existing one and route to help.

---

## Screen Catalog

Six screens compose the end-user workspace. Each has a fixed heading pattern:
an **eyebrow** (tracked uppercase, muted), an **`<h1 id="page-heading">`**
(focusable), and an optional **page description** (muted, max ~65ch). The
primary action sits at the top-right of the heading row.

### 6.1 Dashboard (`dashboard`)

The signed-in landing page. A calm home, not a metrics grid: what the user can
do, what their machines are doing, and how much allowance is left.

**Heading:** title "Dashboard", description "Your machines and allowance at a
glance.", a refresh action at the top-right. The heading is a bare
`PageHeader`.

**Body, in priority order:**

1. **Quick actions** - two cards: "Create a machine" (card surface with an
   accent border, linking to the create form) and the allowance card
   (used/allowed with the segmented meter; unlimited pools read "Unlimited
   machines"; a full allowance embeds the quota-request panel so the next step
   is in place).
2. **Fleet status** - one card for the whole fleet: a summary strip (running /
   paused / stopped counts, each a link to the machine list pre-filtered by
   that status, plus "View all machines"), then the machine rows - powered-on
   machines (running and paused, a paused badge on the latter) first, stopped
   machines appended below greyed to a deactivated look. When every machine is
   off, a line says so above the grey rows.
3. **Pinned machines** (only when the user has pinned any) - rows with a
   status dot, name and node, each linking to the machine detail.
4. **Zero machines** - the page becomes the first-run card shared with the
   machine list: what you can have, create your first machine, open the guide.

Data: one request to the machine list endpoint (the quota rides in its
response); pinned machines are read from the per-browser pins. The dashboard
has no aggregate endpoint of its own.

### 6.2 My machines (`machines`)

A readable list, not a metrics grid.

**Heading:** eyebrow "YOUR WORKSPACE", title "My machines", description "A place
for your projects. Everything you need, nothing you don't." Primary action:
"Create a machine" (orange, plus icon). The heading is a bare `PageHeader`.

**Body, in priority order:**

1. **Quota notice** (only when allowance is full) - a warning notice: "Your
   machine allowance is full" with guidance to ask an administrator. Never
   blocks use of existing machines.
2. **State surface** - exactly one of:
   - **Unavailable** - an error-toned empty state: "We can't reach your
     workspace." Reassures that machines are not deleted; offers "Try again".
   - **Loading** - three skeleton rows (square + name + line + action) with a
     "Finish simulated loading" affordance in the prototype; in production, a
     `TableSkeleton`.
   - **Empty (first visit)** - a teaching empty state: illustration (machines
     icon in a rounded tile with a "+" badge), eyebrow "ROOM FOR YOUR NEXT
     IDEA", title "Your first machine starts here.", body explaining approved
     configurations, primary action "Create your first machine", and a muted
     reassurance line ("Guided choices · Approved configurations · Your own
     space").
   - **List** - the machine collection (below).
3. **Machine collection** - a single bordered container (`machine-collection`)
   with three parts:
   - **Toolbar** - search field (icon + input, capped ~300px), status filter
     select (All / Running / Stopped / Needs attention), and a right-aligned
     count ("`n` machines").
   - **Needs attention** - the one filter value that is not a server status.
     It matches states derived client-side (failed, partial, provisioning), so
     the store fetches every page and the view filters the full set; a
     page-local filter would silently miss a failed machine on page 2.
     Pagination is suppressed while it is on, and the count reads
     "`n` of `m` machines" against the whole list. The server status filter and
     this one clear each other - the row is a single select.
   - **Column labels** - a grid header row (MACHINE / RESOURCES / STATUS / ·),
     hidden below 700px. MACHINE and STATUS are sort buttons
     (`SortButton.svelte`); RESOURCES is plain text, because it carries three
     values and choosing one as "the" sort would be a guess. The row is
     `role="group"` labelled "Sort machines", not a table header.
   - **Rows** - each row is a 4-column grid:
     - **Identity** - OS mark (rounded tile naming the OS family), machine
       name (link to detail), and a tag subtitle. When the list spans clusters
       (no cluster filter active) a cluster chip sits beside the name and the
       link's accessible name carries the cluster too - the same name and VMID
       can exist in two clusters, and the row must say which one it opens.
     - **Resources** - vCPU · GB RAM on one line, GB storage on the next.
       Figures are tabular-num. Desktop only: hidden below 700px, where the
       list is a glance-and-monitor surface (name, cluster, status, action)
       rather than a place to read specs.
     - **Status** - a status pill (dot + label). Tones: running → success-soft,
       provisioning/starting/stopping/partial → warning-soft, failed →
       error-soft, stopped → muted.
     - **Actions** - stopped machines show "Start" (secondary); others show
       "Connect" (running) or "View details" (other states), both secondary.
   - **Row hint** - a single muted line below the row when the state needs
     explanation (provisioning, failed, partial, no-address, stopped). Failed
     and partial hints use the error color.
   - **No results** - when filters match nothing: "No matching machines" with a
     "Clear filters" text button.
   - **Allowance row** - a footer band: "`n / 5` machines used", a 5-segment
     meter (`role="meter"`, filled segments in accent), and "Set by your
     administrator".
4. **Quiet help** - below the collection, a low-key help prompt: book icon,
   "A little help, if you need it.", one line of body, and a "Open the guide"
   text button. Never a banner; never above the list.

### 6.3 Create a machine (`create`)

A **single-page form** with a **live summary rail**. No multi-step wizard in the
chosen concept - all sections are visible at once, the summary updates live, and
the submit button lives in the summary.

**Heading:** back link "My machines", eyebrow "A NEW PLACE TO BUILD", title
"Create a machine", description "A few choices. Your own environment." A
"Team-approved choices" caption with a shield icon sits at the right.

**Layout:** a two-column grid - `creation-form` (fluid) + `creation-summary`
(272px, sticky). Below 700px the summary stacks under the form and becomes
static.

**Form sections** (each a `<fieldset>` with a numbered legend, a description,
and the controls):

1. **01 - Choose your starting point** - offering options as full-width radio
   cards. Each card: OS mark, title + edition, an optional "Good first choice"
   badge (Ubuntu only), a one-line description, and a radio indicator that fills
   with accent when selected. A field note below: "Includes SSH and
   browser-console support. Network and storage are preconfigured."
2. **02 - Give it room to work** - size options as a 3-column grid of radio
   cards (Small / Standard / Large). Each card: name, radio indicator, a
   purpose line, a spec line ("`n` vCPU / `n` GB RAM"), and a storage line. A
   field note: "Not sure? Small is a good place to experiment."
3. **03 - Make it yours** - name + access:
   - **Machine name** - text input, hostname pattern, maxlength 63, with a
     hint and an inline error (shown only after submit). Errors: invalid
     pattern, duplicate name.
   - **Access grid** (2 columns) - login username (text, pattern-validated) and
     SSH public key (select). Each has its own hint.
   - **Access note** - a top-bordered note: "Use the computer that holds your
     SSH private key."
4. **Retention note** - below the last section: "Your choices stay while you
   browse." In production the entered values live in the create store for the
   session.

**Summary rail** (sticky, `creation-summary`):

- Title row: machines icon + "Your new machine".
- **Name** - the entered name, or "Waiting for a name" (muted).
- **OS** - offering name + edition.
- **Details** (`<dl>`) - Size, Processor, Memory, Storage, Login (mono), SSH
  key.
- **Included** - two check rows: "Approved network & storage", "Starts after
  setup".
- **Quota** - "After creation: `n+1 / 5` machines".
- **Submit** - "Create this machine" (orange, full-width, plus icon), disabled
  when blocked. A 10px disclaimer below: "Simulated creation only." (In
  production, replaced by the real provisioning note.)

**Blocked states** (replace the form with an empty state):

- **Quota reached** - "You've reached your machine allowance."
- **No catalog** - "Your catalog isn't ready yet." Explains the admin must
  approve an offering first.
- **Loading** - "Your catalog is still loading."
- **Unavailable** - "We can't load the available choices." Offers "Try again".

**Validation behavior:**

- Native constraint validation (`required`, `pattern`, `maxlength`).
- Duplicate-name check against existing non-failed machines.
- Errors appear only after a submit attempt; the offending field receives
  focus.
- Entered values are preserved across recoverable errors.

### 6.4 Machine detail (`detail`)

**Connection-first.** The page answers "is it ready, and how do I connect?"
before anything else.

**Heading:** back link "My machines". The header sits bare on the warm paper
background - no card, borderless except for the hairline below it, and no
cinematic glow. A detail identity row carries the large OS mark, `<h1>`
machine name (click to rename), and an identity line (size · `VM {id}` in
mono · cluster). At the right: a status pill, the lock badge, the
state-appropriate primary power action - "Shut down" (secondary, running) or
"Start machine" (primary, stopped) - and one overflow menu holding every other
applicable power action (forceful ones confirm first), "Duplicate" and a
destructive "Delete". Admins also get "Switch to SeaBIOS" in that menu. Action
errors and the sr-only status line render once, below the header.

**State banners (above the tabs, in priority order):**

- **Shutdown confirmation** - a warning notice that appears inline when the
  user clicks "Shut down": "Shut down this machine?" with a graceful-shutdown
  explanation, "Keep running" (secondary) and "Confirm shutdown"
  (warning-toned). Never a forced power-off.
- **Provisioning** - a provisioning panel: eyebrow "WE'RE ON IT", title
  "Making room for your next project.", a reassurance line, a 4-step progress
  list (Request accepted → Preparing the disk → Configuring access → Starting
  the machine) with complete/current/pending states, and a "Back to my
  workspace" link.
- **Failed / partial** - an error notice: explains what happened (storage
  unavailable for failed; access config failed for partial), explicitly says
  "Do not create a duplicate" for partial, offers "Review the request" (failed)
  or "Get help from your administrator" (partial), and a collapsible
  "Technical details for your administrator" with a code line.
- **Busy (starting/stopping)** - a neutral notice: "Starting your machine.
  Connection options will appear once it is running." / "Waiting for a graceful
  shutdown. Your files will be kept."

**Tabs** (folder-style: the active tab merges into the panel below, signed by
an orange top edge; flat - one panel per tab, deep links via `?tab=`, the
default Overview omits it; legacy `?tab=configuration&sub=X` and
`?tab=connect` URLs still land on the right panel):

1. **Overview** (default) - a two-column layout at ≥1024px: main column
   (fluid) + a ~300px details rail; it stacks on mobile.
   - **Connect section** - eyebrow "FROM YOUR COMPUTER", title "Connect with
     SSH", one line of body, then the command in a bordered bar:
     `$ ssh user@address` with a copy icon button, and an "Open the console"
     secondary link inline in the section header (new tab). A `<dl>` of
     connection facts (Username, IP address, Network). A connection-help note
     about the private key and team network.
   - **Address unavailable** - when running but no address: "The address isn't
     available yet" with guidance to use the console or ask an admin, the
     console link still offered. "We won't guess an address."
   - **Stopped** - a single compact card: "SSH isn't available right now",
     one line of body, and an inline "Start machine" primary button. No
     console card.
   - **Installing** - "Installation in progress": the console as primary
     action and "Eject the ISO".
   - **Usage charts** - below the connect section: CPU / memory / disk /
     network history (hour / day / week) and the live stream. While the
     machine is not running, a single muted line replaces the charts:
     "History is recorded while the machine runs."
   - **Details rail** - one card with a hairline-divided second section: a
     "Details" `<dl>` (approved size, disk, VM id in mono, cluster in mono;
     node and pool admin-only; the lease expiry - warning colour inside 7
     days - with a small "Extend lease" button and its inline error) and the
     "Description" inline editor (a muted text button when empty, click to
     edit otherwise).
2. **Disks / Network / Hardware / Snapshots** - the configuration panels, one
   flat tab each. Snapshots mounts lazily.
3. **Activity** - a per-machine timeline: rows with a marker, a bold message, a
   "Simulated operation" subtitle, and a time. Empty state: "No operations in
   this demo session yet." Mounts lazily.

**Browser console dialog** (`<dialog>`):

- Header: eyebrow "SIMULATED SESSION", title "`{name} / console`", close button.
- Terminal surface: dark, mono, a `<pre>` transcript (aria-live polite) and a
  prompt input (`user@name:~$`) with a "Send" button.
- Footer: "This is a design demonstration, not a real terminal. Try 'help'."

### 6.5 Activity (`activity`)

**Heading:** eyebrow "NOTHING LOST IN THE BACKGROUND", title "Activity",
description "Know what's happening, even after you leave a page." A "This demo
session" label at the right.

**Body:**

- **In progress** (only when operations are running) - a section listing
  in-flight machines as rows (marker + name + status label + arrow), each
  linking to its detail page.
- **Recent updates** - a timeline of activity rows (marker + bold machine name +
  message + time), each linking to the relevant detail. Empty state: "All quiet
  for now." with a "Go to my machines" link.

### 6.6 Help & guides (`help`)

**Heading:** eyebrow "A LITTLE GUIDANCE", title "You don't need to know
Proxmox.", description "Start here. The infrastructure details can wait."

**Layout:** a two-column grid - articles (fluid) + aside (260px).

- **Articles** - a stack of `<details>` accordions, each with a numbered
  summary ("01 - Create your first machine", "02 - Connect with SSH or your
  browser", …). A `+`/`−` indicator sits at the right. The first article is
  open by default. Each article body is plain prose with inline text-button
  links to the relevant screen.
- **Aside** - a muted card: "New to virtual machines?" with a short
  explanation and a bulleted list of concepts.

### 6.7 Account (`account`)

**Heading:** eyebrow "YOUR PREFERENCES", title "Your account", description "A
workspace that feels comfortable to use."

**Body** (a single `account-panel`, max 780px):

- **Identity** - large avatar (initials), name, "Personal account" subtitle.
- **Preference rows** (top-bordered, space-between):
  - **Appearance** - "Warm light or a quieter dark workspace." with a
    the same light / dark / system theme control.
  - **Language** - "The complete interface is available in English, French, German and Italian."
    with a language select.
- **Field note** - "Authentication, passwords and API tokens are intentionally
  outside this prototype." (In production this is where the password change
  lives - see `/profile`; personal API tokens were removed.)

### 6.8 Public pages (`/` and `/about`)

Outside the workspace: the anonymous layout (slim header, no sidebar) and the
only screens without the eyebrow + `PageHeader` pattern. Each opens on its own
hero, whose `<h1 id="page-heading" tabindex="-1">` keeps the focus contract.
A signed-in user never sees the home page (it redirects to the workspace) but
can reach `/about` from the footer, so `/about` must stand on its own.

**Home (`/`, `features/home/`)** - a scroll page that pitches:

1. **Hero** - product name, `h1` "Your Proxmox VMs,
   self-served.", subtitle, CTAs, three check badges; beside it a miniature of
   the machine list (sample rows, one booting on a loop).
2. **How it works** - three numbered steps joined by a connector that draws on
   scroll.
3. **Capabilities as a server rack** - each capability is a _blade_ (rack
   ear with screws and a `U1`..`U8` label, a status LED) that slides into its
   slot on scroll. On wide screens a sticky rack overview lights the matching
   module and counts "n/8 modules online".
4. **Guardrails** - the three limits (pool quota, cluster gabarit, node
   capacity) on a dot-grid band.
5. **Closing** - one question-headline, log in, about.

**About (`/about`, `features/about/`)** - why PVMSS exists and how it is built:

1. **Hero** - logo tile, `h1` "Your VM, without the ticket.", a one-line lead
   and the longer introduction.
2. **Why PVMSS exists** - a before/after pair: "Without PVMSS" (dashed,
   muted, a ticket loop) beside "With PVMSS" (card, primary rail, checks).
3. **What we hold to** - the five product principles of `PRODUCT.md` as an
   editorial numbered list (`01`..`05`, mono, primary) beside a sticky heading.
4. **How it is built** - browser → PVMSS → Proxmox clusters, with a packet
   travelling each connector and stacked sheets for "one or more" clusters;
   operational facts as chips below.
5. **Who it is for** - users (with the full capability list) and admins
   (with the three limits), side by side.
6. **Closing** - open source (AGPL-3.0, GitHub) beside the session-aware
   call to action.

**Motion vocabulary** (all in `app.css`, all reduced-motion safe):

| Class / helper                    | Use                                                 |
| --------------------------------- | --------------------------------------------------- |
| `reveal()` (`#lib/shared/reveal`) | Fade + rise on scroll-in, once; optional `onShow`   |
| `.pv-blade`                       | Sideways slide-in instead of the rise (rack blades) |
| `.pv-connector`                   | A line that draws itself when its parent reveals    |
| `.pv-boot-*`                      | Status dot + label crossfade, starting → running    |
| `.pv-load`                        | A usage bar breathing between 35% and 100%          |
| `.pv-flow`                        | A packet travelling along a connector               |
| `.pv-pulse`                       | A slow "live" pulse on a small dot                  |
| `.pv-dot-grid`                    | The 18px dot texture behind illustrations and bands |

**Rules:**

- **Content is visible by default.** `reveal()` only hides an element once an
  `IntersectionObserver` is there to show it again; without one, or with
  `prefers-reduced-motion`, everything renders at rest immediately.
- **Every keyframe ends on its resting state** - the global reduced-motion
  rule collapses animations to their last frame.
- **Stagger, don't choreograph.** Siblings delay by 120-150ms; nothing loops
  except the small "alive" signals (booting row, load bars, packets, pulse).
- **Illustrations are decorative and honest.** `aria-hidden`, built from
  tokens and house shapes, sample names only. Never a fabricated metric,
  testimonial, customer logo or benchmark (`PRODUCT.md`, "Evidence on Hand").
- **Advertise only what ships.** A feature that was removed (cloud-init,
  cloud images) is not on either page.
- **Clip, don't hide.** The page root is `overflow-x-clip`, so slide-in
  offsets never cause a horizontal scroll and sticky elements still stick.
- Same palette, font and tokens as the workspace: one orange accent, warm
  paper, no gradients beyond the dot texture and its fade mask.

## State and Feedback Model

The design distinguishes seven operational states for a machine, and the UI
never treats a successful API response as "ready to connect" unless connection
data actually exists.

### Machine states

| State        | Pill tone    | Meaning                                            |
| ------------ | ------------ | -------------------------------------------------- |
| running      | success-soft | Up; address known. SSH + console available.        |
| stopped      | muted        | Down; files kept. Start available.                 |
| provisioning | warning-soft | Request accepted; setup in progress. Leave freely. |
| starting     | warning-soft | Power-on in progress. Connect info pending.        |
| stopping     | warning-soft | Graceful shutdown in progress. Files will be kept. |
| failed       | error-soft   | No VM allocated. Allowance not consumed. Review.   |
| partial      | warning-soft | Created, but access config failed. Stopped.        |

### Safety rules

- **No guessed addresses.** A running machine without a reported address shows
  "The address isn't available yet" and points to the console. The UI never
  fabricates an address.
- **No duplicate creation on uncertain outcomes.** A `partial` machine
  explicitly says "Do not create a duplicate" and routes to help.
- **Bulk is never looser than single.** The forceful actions (`stop`, `reset`)
  confirm before they fire on both paths. The bulk bar confirms too, naming the
  count and the affected machines, because it carries the larger blast radius -
  a single click must not cut power to N guests. There is no undo: a force stop
  cannot be un-stopped, and a fake "undo" that merely starts the guest again
  would be a lie.
- **No readiness claim without connection data.** The "Connect" action on the
  list and the SSH section on detail only render when `status === 'running' &&
address` is truthy.
- **Graceful shutdown, not force-off.** The shutdown action opens an inline
  confirmation that names the behavior ("graceful shutdown, not a forced
  power-off").
- **Value retention.** Entered form values survive recoverable errors and
  variant switches; a reload starts over.

### Feedback surfaces

- **Toasts** - fixed bottom-right (desktop) / bottom-full-width (mobile).
  Variants: success, error, info. Auto-dismiss 5s, manual dismiss. ARIA:
  `role="alert"` for errors, `role="status"` for success/info.
- **Notices** - inline banners within the content flow. Three tones: warning
  (warning-soft), error (error-soft), neutral (subtle). Each has an icon, a
  bold title, a body, and optional actions. Never modal.
- **Empty states** - teaching, not scolding. "Create your first machine" not
  "No VMs found." An illustration, an eyebrow, a title, a body, a primary
  action, and an optional reassurance line.
- **Skeletons** - `.skeleton` with a breathing pulse (reduced-motion safe).
  Used for loading inside content, never spinners.

## Accessibility

Target: WCAG 2.1 AA.

- **Skip link** - "Skip to content" appears on focus, jumps to `#main-content`.
- **Focus management** - the page heading receives focus on screen change;
  scroll resets to top. `:focus-visible` draws a 2px ring offset by a 2px
  background gap (`.pv-focus`); edge-flush controls use the shorter ring with
  no offset so the container edge cannot clip it.
- **Semantics** - `<nav>`, `<main>`, `<header>`, `<footer>`, `<dialog>`,
  `<fieldset>`/`<legend>`, `<dl>`, `role="meter"`, `aria-current="page"`,
  `aria-pressed` for tabs, `aria-live="polite"` for the console transcript and
  provisioning panel, `role="alert"`/`role="status"` for notices and toasts.
- **Keyboard** - every action is reachable by keyboard; the console dialog
  traps focus and restores it on close; escape closes dialogs.
- **Reduced motion** - `prefers-reduced-motion: reduce` disables all
  animations and transitions.
- **Language** - `<html lang>` is set to the active locale (en/fr/de/it).
- **Contrast** - body text ≥ 4.5:1, large text ≥ 3:1, focus rings ≥ 3:1.

## Internationalization

- **Locales:** English (default), French, German and Italian. All are complete for every
  screen, state, and microcopy string.
- **Mechanism:** production uses Paraglide (`web/messages/` +
  `web/project.inlang/`, with generated output in `web/src/lib/paraglide/`).
  The prototype used inline `[en, fr]` tuples for throwaway convenience;
  production must not.
- **Layout:** French strings are ~20–30% longer than English. Layouts must not
  hard-code widths that break under French text; the summary `<dl>` and the
  status pills use `overflow-wrap: anywhere` and `white-space: nowrap`
  respectively to absorb this.
- **Numbers** - disk/memory sizes use the mono face with tabular numbers. The
  unit (`GB`/`Go`) is translated.

## Production Migration Notes

The chosen concept is a **direction**, not a copy. The prototype
(`~/git/gh/pvmss-design-prototypes`) is throwaway validation code. When
migrating into `web/`:

- **Reuse production components** - `Button`, `ButtonLink`, `TextField`,
  `Select`, `FormField`, `FormSection`, `Toolbar`, `Pill`, `Dialog`,
  `EmptyState`, `TableSkeleton`, `Sidebar`, `ThemeToggle`, `LanguageSwitcher`.
  Do not re-implement them from the prototype's hand-rolled classes.
- **Reuse production state** - the existing `vm-create/create.svelte.ts`,
  `vms/list.svelte.ts`, `vms/detail.svelte.ts`, and
  `tasks/` stores. The prototype's `PrototypeState` is a mock; the real state
  model already exists.
- **Use Paraglide** (`web/messages/` + `web/project.inlang/`, output in
  `web/src/lib/paraglide/`) for all strings, not inline tuples.
- **Use the existing token system** in `web/src/app.css` - the prototype's
  `--page`/`--surface`/`--accent` variables are the same warm identity expressed
  in OKLCH; production already has them as `--background`/`--card`/`--primary`.
- **Map the screens to routes:**
  - `machines` → `/vms` (becomes the signed-in landing)
  - `create` → `/vms/create`
  - `detail` → `/vms/[cluster]/[id]`
  - `activity` → `/activity` (shipped)
  - `help` → `/docs` (existing in-app docs)
  - `account` → `/profile`
- **Add production tests** - Vitest for stores, Playwright for the creation
  flow and state scenarios, accessibility checks, responsive checks, and
  bilingual checks as the design is migrated.
- **Update `WORKFLOWS.md`** for any approved user-facing workflow changes
  (creation model, connection-first detail, activity surface).
