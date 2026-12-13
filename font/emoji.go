package font

import (
	"os"
	"path/filepath"
	"runtime"
)

// emojiFiles are where each system keeps the font Chrome draws emoji in
// when the page's fonts lack them: Noto Color Emoji, which fontconfig
// finds on Linux, Apple Color Emoji on macOS and Segoe UI Emoji on
// Windows.
func emojiFiles() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/System/Library/Fonts/Apple Color Emoji.ttc"}
	case "windows":
		dir := os.Getenv("WINDIR")
		if dir == "" {
			dir = `C:\Windows`
		}
		return []string{filepath.Join(dir, "Fonts", "seguiemj.ttf")}
	}
	return []string{
		"/usr/share/fonts/truetype/noto/NotoColorEmoji.ttf",
		"/usr/share/fonts/noto/NotoColorEmoji.ttf",
		"/usr/share/fonts/google-noto-emoji/NotoColorEmoji.ttf",
		"/usr/share/fonts/noto-emoji/NotoColorEmoji.ttf",
		"/usr/share/fonts/truetype/noto-color-emoji/NotoColorEmoji.ttf",
	}
}

// Emoji is the face of the system's emoji font, loaded the first time it
// is asked for, or -1 if there is none.
func (c *Cache) Emoji() int {
	c.emojiOnce.Do(func() {
		c.emoji = -1
		for _, name := range emojiFiles() {
			b, err := os.ReadFile(name)
			if err != nil {
				continue
			}
			if k, err := c.AddFace(b, 0); err == nil {
				c.emoji = int(k)
				return
			}
		}
	})
	return c.emoji
}
