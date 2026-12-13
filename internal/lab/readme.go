package lab

import (
	"net/url"
	"regexp"
	"strings"
)

// CleanReadme adapts a Vulhub README for vuldeploy's walkthrough:
//   - the link to the Chinese translation is dropped, full-width punctuation
//     becomes ASCII, and Chinese text outside code and links is removed
//     (code keeps it: some payloads depend on those exact characters);
//   - the docker compose commands that start the environment are dropped,
//     with the sentence that introduces them, since vuldeploy starts it.
//
// Commands used during the exercise (exec, logs, restart) are kept.
func CleanReadme(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if zhLink.MatchString(line) {
			continue
		}
		if fence := fenceOpen.FindStringSubmatch(line); fence != nil {
			end := i + 1
			for end < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[end]), fence[1]) {
				end++
			}
			block := lines[i+1 : min(end, len(lines))]
			if isSetupBlock(block) {
				out = dropLeadIn(out)
				i = end
				continue
			}
			out = append(out, line)
			for _, l := range block {
				out = append(out, cleanCode(l))
			}
			if end < len(lines) {
				out = append(out, lines[end])
			}
			i = end
			continue
		}
		if line != "" {
			if line = dropSetupSentences(line); line == "" {
				continue
			}
		}
		out = append(out, cleanProse(line))
	}
	return strings.Join(dropEmptySections(out), "\n")
}

var (
	zhLink    = regexp.MustCompile(`^\s*\[[^\]]*\]\(\.?/?README\.zh-cn\.md\)\s*$`)
	fenceOpen = regexp.MustCompile("^\\s*(```|~~~)")
	// A command that starts the environment, which vuldeploy does itself.
	// "run" starts a server when it publishes ports, or initialises a database.
	setupCmd = regexp.MustCompile(`^(\w+=\S*\s+)*(sudo\s+)?docker[- ]compose\s+(up|build|pull|run\s+(--rm\s+)?[\w.-]*init[\w.-]*\s*$|run\s.*\s-p\s)`)
	// A sentence telling the reader to run one of those, or to check they started.
	setupSentence = regexp.MustCompile("`?(\\w+=\\S*\\s+)*docker[- ]compose (up|build|pull|ps)\\b")
	// A sentence introducing such commands: "Execute the following command to start a server:".
	leadIn   = regexp.MustCompile(`(?i)(\b(start|run|build|launch|set ?up|compile|execute|create|spin)\b.*:\s*$|(following|below) commands?\b)`)
	afterRun = regexp.MustCompile(`(?i)^(after|once)\s+(you\s+)?(successfully\s+)?(running|executing|executed|run|start|starting|started)\s+(the\s+)?(above\s+)?(command|commands|environment)(\s+above)?\s*,\s*`)
	heading  = regexp.MustCompile(`^#{1,6}\s`)

	cjk         = regexp.MustCompile(`[\p{Han}\p{Hiragana}\p{Katakana}\x{3000}-\x{303f}]+`)
	mdLink      = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]+)\)`)
	keepAsIs    = regexp.MustCompile("`[^`]*`|\\(https?://[^)\\s]*\\)|<https?://[^>]*>|https?://\\S+")
	inChinese   = regexp.MustCompile(`(?i),?\s*(and\s+)?in Chinese as\b[^,.]*`)
	fullWidth   = strings.NewReplacer("（", " (", "）", ") ", "：", ": ", "，", ", ", "、", ", ", "。", ". ", "；", "; ", "！", "! ", "？", "? ", "《", "\"", "》", "\"", "【", "[", "】", "]", "　", " ")
	spaces      = regexp.MustCompile(`[ \t]{2,}`)
	spaceBefore = regexp.MustCompile(`\s+([,.:;!?)])`)
)

// dropSetupSentences removes the sentences of a line that mention starting
// the environment; it returns "" when nothing else is left.
func dropSetupSentences(line string) string {
	if !setupSentence.MatchString(line) {
		return line
	}
	var keep []string
	for _, sentence := range splitSentences(line) {
		if !setupSentence.MatchString(sentence) {
			keep = append(keep, sentence)
		}
	}
	text := strings.TrimSpace(strings.Join(keep, " "))
	if text == "" || afterRun.MatchString(text) && afterRun.FindString(text) == text {
		return ""
	}
	return text
}

// splitSentences splits at ". ", "! " and "? " outside code spans.
func splitSentences(line string) []string {
	var out []string
	start, code := 0, false
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '`':
			code = !code
		case !code && strings.ContainsRune(".!?", rune(line[i])) && (i+1 == len(line) || line[i+1] == ' '):
			out = append(out, strings.TrimSpace(line[start:i+1]))
			start = i + 1
		}
	}
	if rest := strings.TrimSpace(line[start:]); rest != "" {
		out = append(out, rest)
	}
	return out
}

func isSetupBlock(block []string) bool {
	cmds := 0
	for _, l := range block {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if !setupCmd.MatchString(l) {
			return false
		}
		cmds++
	}
	return cmds > 0
}

// dropLeadIn removes the sentence just before a dropped setup block when it
// introduces it, along with blank lines between them.
func dropLeadIn(out []string) []string {
	n := len(out)
	for n > 0 && strings.TrimSpace(out[n-1]) == "" {
		n--
	}
	if n > 0 && !heading.MatchString(out[n-1]) && len(out[n-1]) < 200 && leadIn.MatchString(out[n-1]) {
		return out[:n-1]
	}
	return out
}

// dropEmptySections removes headings left with no content and rewords
// "After running the commands above," now that there are none.
func dropEmptySections(lines []string) []string {
	var out []string
	for i, l := range lines {
		if heading.MatchString(l) {
			j := i + 1
			for j < len(lines) && strings.TrimSpace(lines[j]) == "" {
				j++
			}
			if j < len(lines) && heading.MatchString(lines[j]) && headingLevel(lines[j]) <= headingLevel(l) {
				continue
			}
		}
		if m := afterRun.FindString(l); m != "" {
			rest := l[len(m):]
			if rest != "" {
				l = "Once the lab is running, " + rest
			}
		}
		out = append(out, l)
	}
	// Collapse the blank lines that dropped blocks leave behind.
	var tidy []string
	for _, l := range out {
		if strings.TrimSpace(l) == "" && len(tidy) > 0 && strings.TrimSpace(tidy[len(tidy)-1]) == "" {
			continue
		}
		tidy = append(tidy, l)
	}
	return tidy
}

func headingLevel(l string) int { return len(l) - len(strings.TrimLeft(l, "#")) }

// cleanProse removes Chinese text from a line of prose, leaving code spans
// and URLs as they are.
func cleanProse(line string) string {
	if !cjk.MatchString(line) && !strings.ContainsAny(line, "（）：，、。；！？《》【】　") {
		return line
	}
	line = mdLink.ReplaceAllStringFunc(line, func(m string) string {
		sub := mdLink.FindStringSubmatch(m)
		if !cjk.MatchString(sub[1]) {
			return m
		}
		label := "reference"
		if u, err := url.Parse(sub[2]); err == nil && u.Host != "" {
			label = u.Host
		}
		return "[" + label + "](" + sub[2] + ")"
	})
	line = inChinese.ReplaceAllString(line, "")
	indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	var b strings.Builder
	last := 0
	for _, loc := range keepAsIs.FindAllStringIndex(line, -1) {
		b.WriteString(cleanText(line[last:loc[0]]))
		b.WriteString(line[loc[0]:loc[1]])
		last = loc[1]
	}
	b.WriteString(cleanText(line[last:]))
	return indent + strings.TrimSpace(b.String())
}

func cleanText(s string) string {
	s = fullWidth.Replace(s)
	s = cjk.ReplaceAllString(s, "")
	s = spaces.ReplaceAllString(s, " ")
	return spaceBefore.ReplaceAllString(s, "$1")
}

// cleanCode keeps code as written, except a comment that is only a Chinese
// word between alternatives ("// 或", "or").
func cleanCode(line string) string {
	return strings.Replace(line, "// 或", "// or", 1)
}
