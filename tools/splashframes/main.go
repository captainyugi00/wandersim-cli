// Command splashframes renders wordmark frames for visual review.
// Development tool; not shipped.
//
//	go run ./tools/splashframes -theme mono -frames 0,12,24,60
package main

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/captainyugi00/wandersim-cli/internal/assets"
	"github.com/captainyugi00/wandersim-cli/internal/brand/glyph"
	"github.com/captainyugi00/wandersim-cli/internal/brand/kit"
	"github.com/captainyugi00/wandersim-cli/internal/brand/theme"
	"github.com/captainyugi00/wandersim-cli/internal/brand/wordmark"
)

// defaultWidth is a classic terminal width.
const defaultWidth = 80

func main() {
	name := flag.String("theme", "mono", "theme")
	frames := flag.String("frames", "0", "comma-separated frame numbers")
	width := flag.Int("width", defaultWidth, "terminal width")
	flag.Parse()
	if err := run(theme.Name(*name), *frames, *width); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(name theme.Name, frames string, width int) error {
	themes, err := theme.Load(assets.FS(), theme.Dir, name)
	if err != nil {
		return err
	}
	sets, err := glyph.Load(assets.FS())
	if err != nil {
		return err
	}
	spec, err := wordmark.Load(assets.FS())
	if err != nil {
		return err
	}
	k := kit.New(themes[0], sets.Unicode)
	art, err := wordmark.New(spec, k, width)
	if err != nil {
		return err
	}
	for _, f := range strings.Split(frames, ",") {
		n, err := strconv.Atoi(f)
		if err != nil {
			return err
		}
		fmt.Println(k.Section("frame " + f))
		fmt.Println(art.Frame(n))
		fmt.Println()
	}
	fmt.Println(k.Wordmark("wandersim", true))
	return nil
}
