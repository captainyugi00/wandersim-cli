# Brand

`// taken from the rendered wandersim.lol, not guessed`

Source: computed styles and screenshots of the live site (2026-12-03). The
site renders the `data-bw` theme, so **mono is the default**. The site's
CSS also defines two more palettes; we ship them as alternative themes.

## Palettes

| token | mono (default) | forest | ember |
|---|---|---|---|
| background | `#0a0a0a` | `#0e1b16` | `#0b0b0c` |
| foreground | `#f2f2f2` | `#e9efe9` | `#f5f5f6` |
| card | `#141414` | `#152720` | `#0f0f11` |
| muted | `#1a1a1a` | `#1b3128` | `#18181b` |
| muted-foreground | `#8f8f8f` | `#8fa69a` | `#8e8e95` |
| accent | `#1f1f1f` | `#1f392e` | `#ffffff0f` |
| primary | `#f2f2f2` | `#f0cf5e` | `#ff8a3d` |
| primary-foreground | `#0a0a0a` | `#12261f` | `#0f0f11` |
| border | `#f2f2f2` @ 16% | `#e9efe9` @ 13% | `#ffffff` @ 8% |
| destructive | `#f07a6a` | `#f07a6a` | `#ff6369` |
| stream | `#9a9a9a` | `#5fa87a` | `#ff8a3d` |
| stream-word | `#f2f2f2` | `#f0cf5e` | — |
| stream-packet | `#8f8f8f` | `#8fd3a8` | `#3ecf8e` |
| chart 1–5 | `#f2f2f2 #cfcfcf #9a9a9a #6f6f6f #4a4a4a` | `#f0cf5e #8fd3a8 #5fa87a #8fa69a #f07a6a` | — |

The `/world` sprites add terminal-only tokens with no site
counterpart: `outline`, three skin tones, four hair colors and four
shirts (each with a `_shade` or `_light` partner for one-side shading),
and `trousers`. The furniture has its own `desk`, `desk_shade` and
`chair`, in values apart from every shirt, so a seated worker never
merges with the desk. Mono keeps them all greyscale; the people read
through value contrast and the outline.

Values live in `internal/assets/data/themes/*.json`, never in Go code.
Terminal-only tokens color rendered answers: `link` and the `syntax_*`
tokens of highlighted code. Mono keeps them grey; forest and ember map
them onto their own palette by reference. The keyword lists live in
`internal/assets/data/syntax.json`.

## Type

The site uses Geist and Geist Mono. A terminal uses the user's font, so
hierarchy comes from weight (bold), inversion and dimming, not size.

## Motifs

| site | terminal component |
|---|---|
| `> wandersim▮`: wordmark with a block caret, `blink` 1.1 s `steps(1)` | `kit.Caret`, `kit.Wordmark` |
| window chrome `○ ○ ○   title   [x]` | `kit.Window`; also frames fenced code in answers, titled with the language |
| `// section` labels in muted mono | `kit.Section` |
| `$ command` with a dim `$` | `kit.Prompt` |
| `? Question (↑↓ enter)` + inverted selection bar with `›` | `kit.Select` |
| `├── ▾ folder/ (n)`, `│`, `└──`, `▸` | `kit.Tree` |
| inverted chips `abliterated`, `uncensored`, `promo` | `kit.Chip` |
| output-price bars `█████░░░░` | `kit.Bar` |
| `[ open your dashboard ]` (filled) / `[ see the models ]` (outline) | `kit.Button` |
| receipt: key/value rows, dashed rule, bold total | `kit.Receipt` |
| `+` bullets | `kit.List` |
| footer: inverted `WANDERSIM` · centered stats · `© 2026` | `kit.StatusBar` |
| hero: the word drawn with density glyphs (`@#$%&8*`) over a scrambling character field | `wordmark` splash |

## Motion

- Caret: hard blink, 1.1 s period, no easing.
- `rise`: elements enter from 10 px below with fade. In the terminal: new
  lines enter one row low and dim, then settle.
- Hero: the glyph field re-scrambles continuously; letters keep their
  density shape.
- Default transition: 150 ms, cubic-bezier(.4, 0, .2, 1).

## Voice

Short, blunt, lowercase-leaning, developer-facing. "No refusals. No
lectures." / "Tell it where. Get the code." / "Start with a dollar."
