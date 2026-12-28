package dashboard

import (
	"fmt"
	"image/color"
	"strconv"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type canvasStyle struct {
	fg, bg                     string
	bold, faint, italic, under bool
}

func (p palette) hasCanvas() bool { return p.tokens.canvas != nil }

func (p palette) themedView(content string, width, height int) tea.View {
	if p.hasCanvas() {
		content = p.paintCanvas(content, width, height)
	}
	return altScreenView(content)
}

func sgrColor(prefix string, c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("%s;2;%d;%d;%d", prefix, r>>8, g>>8, b>>8)
}

func parseCanvasSGR(params string, style *canvasStyle) {
	if params == "" {
		params = "0"
	}
	values := strings.Split(params, ";")
	for i := 0; i < len(values); {
		code, err := strconv.Atoi(values[i])
		if err != nil {
			i++
			continue
		}
		switch code {
		case 0:
			*style = canvasStyle{}
		case 1:
			style.bold = true
		case 2:
			style.faint = true
		case 3:
			style.italic = true
		case 4:
			style.under = true
		case 22:
			style.bold, style.faint = false, false
		case 23:
			style.italic = false
		case 24:
			style.under = false
		case 39:
			style.fg = ""
		case 49:
			style.bg = ""
		case 38, 48:
			if i+1 >= len(values) {
				i++
				continue
			}
			mode, err := strconv.Atoi(values[i+1])
			if err != nil {
				i++
				continue
			}
			length := 0
			switch mode {
			case 5:
				length = 3
			case 2:
				length = 5
			default:
				i += 2
				continue
			}
			if i+length > len(values) {
				i = len(values)
				continue
			}
			sequence := strings.Join(values[i:i+length], ";")
			if code == 38 {
				style.fg = sequence
			} else {
				style.bg = sequence
			}
			i += length
			continue
		default:
			if (code >= 30 && code <= 37) || (code >= 90 && code <= 97) {
				style.fg = strconv.Itoa(code)
			} else if (code >= 40 && code <= 47) || (code >= 100 && code <= 107) {
				style.bg = strconv.Itoa(code)
			}
		}
		i++
	}
}

func (s canvasStyle) sgr(canvasBG, canvasInk string) string {
	codes := []string{"0"}
	if s.bold {
		codes = append(codes, "1")
	}
	if s.faint {
		codes = append(codes, "2")
	}
	if s.italic {
		codes = append(codes, "3")
	}
	if s.under {
		codes = append(codes, "4")
	}
	if s.fg != "" {
		codes = append(codes, s.fg)
	} else {
		codes = append(codes, canvasInk)
	}
	if s.bg != "" {
		codes = append(codes, s.bg)
	} else {
		codes = append(codes, canvasBG)
	}
	return "\x1b[" + strings.Join(codes, ";") + "m"
}

type canvasCell struct {
	text  string
	width int
	style canvasStyle
}

func (p palette) paintCanvasLine(line string, width int, canvasBG, canvasInk string) string {
	cells := make([]canvasCell, 0, width)
	style := canvasStyle{}
	used := 0
	for i := 0; i < len(line) && used < width; {
		if line[i] == 0x1b {
			if i+1 < len(line) && line[i+1] == '[' {
				end := i + 2
				interrupted := false
				for end < len(line) {
					if line[end] == 0x1b {
						interrupted = true
						break
					}
					if line[end] >= '@' && line[end] <= '~' {
						break
					}
					end++
				}
				if interrupted {
					i = end
					continue
				}
				if end >= len(line) {
					break
				}
				if line[end] == 'm' {
					parseCanvasSGR(line[i+2:end], &style)
				}
				i = end + 1
				continue
			}
			if i+1 < len(line) && (line[i+1] == ']' || line[i+1] == 'P' || line[i+1] == '_' || line[i+1] == '^' || line[i+1] == 'X') {
				end := i + 2
				for end < len(line) {
					if line[end] == 0x07 {
						end++
						break
					}
					if line[end] == 0x1b && end+1 < len(line) && line[end+1] == '\\' {
						end += 2
						break
					}
					end++
				}
				i = end
				continue
			}
			i += 2
			continue
		}
		r, size := utf8.DecodeRuneInString(line[i:])
		runeText := string(r)
		runesWidth := ansi.StringWidth(runeText)
		i += size
		if runesWidth == 0 {
			if len(cells) > 0 {
				cells[len(cells)-1].text += runeText
			}
			continue
		}
		if used+runesWidth > width {
			break
		}
		cells = append(cells, canvasCell{text: runeText, width: runesWidth, style: style})
		used += runesWidth
	}
	blank := canvasStyle{}
	for used < width {
		cells = append(cells, canvasCell{text: " ", width: 1, style: blank})
		used++
	}
	var out strings.Builder
	lastStyle := canvasStyle{fg: "initial", bg: "initial"}
	for _, cell := range cells {
		if cell.style != lastStyle {
			out.WriteString(cell.style.sgr(canvasBG, canvasInk))
			lastStyle = cell.style
		}
		out.WriteString(cell.text)
	}
	out.WriteString("\x1b[0m")
	return out.String()
}

func (p palette) paintCanvas(content string, width, height int) string {
	if !p.hasCanvas() {
		return content
	}
	if width <= 0 || height <= 0 {
		return ""
	}
	canvasBG := sgrColor("48", p.tokens.canvas)
	canvasInk := sgrColor("38", p.tokens.ink)
	lines := strings.Split(content, "\n")
	out := make([]string, height)
	for row := 0; row < height; row++ {
		line := ""
		if row < len(lines) {
			line = lines[row]
		}
		out[row] = p.paintCanvasLine(line, width, canvasBG, canvasInk)
	}
	return strings.Join(out, "\n")
}
