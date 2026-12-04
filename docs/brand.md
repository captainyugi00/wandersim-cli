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
| hero (`AsciiField`): a drifting glyph field; `wandersim`, `abliterated`, `uncensored` swept in by a bright scramble edge and drawn in dense glyphs (`@#%&$80`) | `wordmark.Hero`, above the welcome lines |

## Hero

`internal/brand/wordmark` ports the site's `AsciiField` cell for cell;
every number lives in `internal/assets/data/wordmark.json`. One
terminal cell is one cell of the site's grid.

- **Word mask.** Each word is drawn in Geist ExtraBold, the site's
  font (`internal/assets/data/fonts`, SIL OFL 1.1, license beside it),
  with `golang.org/x/image/font/opentype` onto a canvas of 8×16-pixel
  cells, a terminal cell's shape. A cell belongs to the word when the
  alpha at its center is above 120/255. The word is centered, its em
  box's middle at 0.4 of the height, sized to 0.88 of the width as on
  the site. The site also caps the size at 0.36 of the height, for a
  hero about 50 rows tall; the terminal hero is 12 rows, so the cap is
  1.2 of the height (`mask.height_fill`), which keeps the word legible.
  Masks are cached per size and rebuilt on resize.
- **Field.** Every cell holds a random glyph from the site's table,
  re-randomized with chance .004 per frame, at intensity
  `.02 + .3·s³` of the site's two-sine wave `s(x, y, t)`.
- **Timeline.** After .3 s each word sweeps in left to right over 1.4 s
  behind a two-column scramble edge, then holds until 4.2 s; the
  previous word stays where the edge has not reached. Before the first
  sweep the first word shows as a dim preview.
- **Glitch.** Every 1.2–3.6 s a band of 3–8 rows shifts 3–16 columns
  for .12–.24 s, 1.25× brighter, a quarter of its cells scrambled.
- **Shades.** Intensity is cut into 16 levels, painted as 16 mixes of
  the theme's foreground into its background; levels 12 and up are
  bold, so the word still reads where the terminal has no color. The
  terminal's color profile downsamples the shades.
- **Where.** An empty session shows the hero above the welcome lines,
  `ui.hero.rows` tall (fewer on a short terminal, hidden under
  `ui.hero.min_rows`), across the transcript's width. Frames are
  computed on the shell's animation ticks (`ui.fps`, 30 as on the site)
  and View only reads the last one. When the first prompt is sent, the
  hero freezes on its frame and scrolls away with the transcript, and
  the ticks stop. `/clear` brings it back. With `ui.animations` off it
  shows the site's reduced-motion frame, t = 6 s, and never ticks.

## Motion

- Caret: hard blink, 1.1 s period, no easing. The header's `> wandersim▮`
  blinks with the prompt's caret.
- `rise`: elements enter from 10 px below with fade. In the terminal: new
  lines enter one row low and dim, then settle.
- Hero: see above.
- Working line (#217): while a turn runs, its last line, just above
  the prompt, reads
  `✶ Wandering… (12s · ↑ 18.4k in (12.1k cached) · ↓ 1.2k out · ∴ 340 thinking · writing)`,
  all in the primary tone. The spinner `· ✢ ✳ ✶ ✻ ✽` plays forwards
  and back on wall time (`ui.working.glyph_interval`, 120 ms), never
  per frame; running tool cards and swarm marks share its glyph. The
  verb is picked per turn from `text.json` `working.verbs`, wandersim's
  own (wandering, drifting, scouting, mapping…), and a bright band of
  three letters (the strong tone) sweeps across it on
  `ui.working.shimmer_interval`. The parenthetical holds elapsed time,
  then the turn's tokens by kind, in fixed order and compact numbers:
  `↑` input with its cached part, `↓` output, `∴` thinking; a kind at 0
  is left out except output. Live counts are estimated from the stream
  and settled to the provider's usage, easing over
  `ui.working.count_frames` frames. Last comes the state: `thinking with
  <effort> effort`, `writing`, `running <tool>` or `running N tools`,
  `retrying in Ns, attempt k`, `waiting for permission`. A narrow
  terminal drops the cached part, then thinking, then input; elapsed and
  output stay. The ASCII set draws `. + x *` and `^ v ~`. With
  animations off the glyph stands on `✽` and nothing shimmers. The
  `/agents` focus view draws the same line over its input while the
  agent works, from the agent's metered usage.
- Default transition: 150 ms, cubic-bezier(.4, 0, .2, 1).

## Voice

Short, blunt, lowercase-leaning, developer-facing. "No refusals. No
lectures." / "Tell it where. Get the code." / "Start with a dollar."
