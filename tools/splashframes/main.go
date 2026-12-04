// Command splashframes renders frames of the wordmark hero for visual
// review. Development tool; not shipped.
//
//	go run ./tools/splashframes -theme mono -at 0.1,0.9,2,4.8 -cols 120 -rows 12
//	go run ./tools/splashframes -plain -from 12 -at 2
package main

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/brand/wordmark"
)

// Defaults: a classic terminal width and the hero's default height.
const (
	defaultCols = 80
	defaultRows = 12
	defaultSeed = 207
)

func main() {
	name := flag.String("theme", "mono", "theme")
	at := flag.String("at", "2", "comma-separated moments, in seconds")
	cols := flag.Int("cols", defaultCols, "width in cells")
	rows := flag.Int("rows", defaultRows, "height in rows")
	seed := flag.Uint64("seed", defaultSeed, "random seed")
	plain := flag.Bool("plain", false, "glyphs only, no color")
	from := flag.Int("from", 1, "with -plain, show only cells at this level or brighter")
	flag.Parse()
	if err := run(theme.Name(*name), *at, *cols, *rows, *seed, *plain, *from); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(name theme.Name, moments string, cols, rows int, seed uint64, plain bool, from int) error {
	themes, err := theme.Load(assets.FS(), theme.Dir, name)
	if err != nil {
		return err
	}
	spec, err := wordmark.Load(assets.FS())
	if err != nil {
		return err
	}
	pal := wordmark.NewPalette(spec, themes[0])
	for _, m := range strings.Split(moments, ",") {
		t, err := strconv.ParseFloat(m, 64)
		if err != nil {
			return err
		}
		h := wordmark.New(spec, rand.New(rand.NewPCG(seed, seed))) //nolint:gosec // a replayable frame, not a secret
		h.Resize(cols, rows)
		h.Step(t)
		lines := h.PlainFrom(from)
		if !plain {
			lines = h.Lines(pal)
		}
		fmt.Printf("t=%ss\n%s\n\n", m, strings.Join(lines, "\n"))
	}
	return nil
}
