// Package players is the Minecraft player manager (Phoenix): it reads who
// is online from the answer to the "list" console command, reads the
// whitelist, operators and bans from the server's JSON files, and builds
// the console commands that change them.
package players

import (
	"regexp"
	"strconv"
	"strings"
)

// nameRe matches the player names commands accept: Java names are 3 to 16
// letters, digits and underscores; Geyser/Floodgate adds a "." or "*"
// prefix for Bedrock players and allows a few more characters. Nothing
// else gets through, so a name can never add words to a command.
var nameRe = regexp.MustCompile(`^[.*]?[A-Za-z0-9_]{1,24}$`)

// ValidName reports whether name can be put in a command.
func ValidName(name string) bool { return nameRe.MatchString(name) }

var (
	// ansiRe matches terminal colour codes and § formatting codes.
	ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|§.`)
	// prefixRe matches the logger's prefix, such as "[12:00:00 INFO]: ",
	// "[12:00:00] [Server thread/INFO]: " or Forge's extra "[minecraft/DedicatedServer]: ".
	prefixRe = regexp.MustCompile(`^(?:\[[^\]]*\]\s*)+:\s*`)
	// Vanilla 1.13+, Paper, Fabric and Forge: "There are 2 of a max of 20 players online: Steve, Alex".
	listModernRe = regexp.MustCompile(`There are (\d+) of a max(?: of)? (\d+) players online:?\s*(.*)$`)
	// Older servers and Spigot: "There are 2/20 players online:", names on the next line.
	listLegacyRe = regexp.MustCompile(`There are (\d+)/(\d+) players online:?\s*(.*)$`)
	// EssentialsX: "There are 2 out of maximum 20 players online.", then "group: names" lines.
	listEssentialsRe  = regexp.MustCompile(`There are (\d+) out of (?:a )?maximum (\d+) players online`)
	essentialsGroupRe = regexp.MustCompile(`^[^:]{1,40}:\s*(.+)$`)
)

// clean strips colour codes and the logger prefix from a console line.
func clean(line string) string {
	line = ansiRe.ReplaceAllString(line, "")
	line = strings.TrimRight(line, "\r\n ")
	return prefixRe.ReplaceAllString(line, "")
}

// splitNames splits "Steve, Alex" and keeps the parts that look like names.
// EssentialsX can show "[AFK]" or a nickname prefix such as "~Steve".
func splitNames(s string) []string {
	var out []string
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		part = strings.TrimPrefix(part, "[AFK]")
		part = strings.TrimPrefix(part, "[HIDDEN]")
		part = strings.TrimSpace(strings.TrimPrefix(part, "~"))
		if ValidName(part) {
			out = append(out, part)
		}
	}
	return out
}

// Online is who is on the server.
type Online struct {
	// Known is false when the server did not answer "list" in time (or
	// answered in a format this does not read).
	Known   bool     `json:"known"`
	Count   int      `json:"count"`
	Max     int      `json:"max"`
	Players []string `json:"players"`
}

// ParseList finds the last answer to "list" in console lines.
func ParseList(lines []string) (Online, bool) {
	cleaned := make([]string, len(lines))
	for i, l := range lines {
		cleaned[i] = clean(l)
	}
	for i := len(cleaned) - 1; i >= 0; i-- {
		l := cleaned[i]
		if !strings.Contains(l, "There are ") {
			continue
		}
		if m := listModernRe.FindStringSubmatch(l); m != nil {
			return online(m[1], m[2], m[3], cleaned[i+1:], false), true
		}
		if m := listLegacyRe.FindStringSubmatch(l); m != nil {
			return online(m[1], m[2], m[3], cleaned[i+1:], false), true
		}
		if m := listEssentialsRe.FindStringSubmatch(l); m != nil {
			return online(m[1], m[2], "", cleaned[i+1:], true), true
		}
	}
	return Online{}, false
}

func online(count, maxPlayers, rest string, next []string, essentials bool) Online {
	o := Online{Known: true, Players: []string{}}
	o.Count, _ = strconv.Atoi(count)
	o.Max, _ = strconv.Atoi(maxPlayers)
	if o.Count == 0 {
		return o
	}
	if names := splitNames(rest); len(names) > 0 {
		o.Players = names
		return o
	}
	// The names are on the following lines: one line for older servers,
	// one line per group for EssentialsX.
	for _, l := range next {
		if len(o.Players) >= o.Count {
			break
		}
		if essentials {
			m := essentialsGroupRe.FindStringSubmatch(l)
			if m == nil {
				break
			}
			o.Players = append(o.Players, splitNames(m[1])...)
			continue
		}
		o.Players = append(o.Players, splitNames(l)...)
		break
	}
	return o
}

// newLines returns the lines of after that come after the lines of before:
// the console output since before was read.
func newLines(before, after []string) []string {
	if len(before) == 0 {
		return after
	}
	last := before[len(before)-1]
	for i := len(after) - 1; i >= 0; i-- {
		if after[i] != last {
			continue
		}
		// Check one more line, so a repeated line does not mislead.
		if len(before) > 1 && i > 0 && after[i-1] != before[len(before)-2] {
			continue
		}
		return after[i+1:]
	}
	// Everything scrolled by: all of after is new.
	return after
}
