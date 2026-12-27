# Kuda Brand Kit

Vector brand assets for **Kuda (`δ&` — *Delta Andromedae*)** by M31 Labs. All assets are self-contained SVG files with no external font or image dependencies.

## Palette

| Role | Dark Theme | Light Theme |
| --- | --- | --- |
| Primary background | `#010309` | `#f8fafc` |
| Primary foreground / mark | `#eef5f8` | `#010309` |
| Accent star | `#f59e0b` | `#d97706` |
| Divider rule | `#334155` | `#cbd5e1` |
| Secondary lockup text | `#94a3b8` | `#475569` |

## Assets

| File | Dimensions | Usage |
| --- | --- | --- |
| `kuda-mark-dark.svg` | `512 × 512` | Square mark on dark `#010309` background (avatars, docs). |
| `kuda-mark-light.svg` | `512 × 512` | Square mark on light `#f8fafc` background. |
| `kuda-mark-transparent-dark.svg` | `512 × 512` | Light-foreground mark on transparent background for dark surfaces. |
| `kuda-mark-transparent-light.svg` | `512 × 512` | Dark-foreground mark on transparent background for light surfaces. |
| `kuda-mark-mono.svg` | `512 × 512` | Single-color mark for print, stamping, or monochrome UI. |
| `kuda-favicon.svg` | `512 × 512` | Simplified high-contrast icon for browser tabs and app icons. |
| `kuda-m31-lockup-dark.svg` | `1280 × 420` | Horizontal Kuda / M31 Labs lockup on dark `#010309` background. |
| `kuda-m31-lockup-light.svg` | `1280 × 420` | Horizontal Kuda / M31 Labs lockup on light `#f8fafc` background. |
| `kuda-social-card.svg` | `1280 × 640` | Open Graph / social preview card. |

## Usage

- Prefer adaptive `<picture>` markup in Markdown and HTML so dark and light themes swap automatically:

```html
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/brand/kuda-m31-lockup-dark.svg" />
  <source media="(prefers-color-scheme: light)" srcset="assets/brand/kuda-m31-lockup-light.svg" />
  <img alt="Kuda — M31 Labs" src="assets/brand/kuda-m31-lockup-dark.svg" width="640" />
</picture>
```

- Keep clear space around the mark equal to at least the width of the amber star (`~10%` of the mark width) and do not skew, recolor the accent, or alter path proportions.
