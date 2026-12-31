package language

import "strings"

// firstOfList reads what `defaults read` prints for a list: a line for each
// item between parentheses, with a comma and mostly in quotes.
func firstOfList(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if item := strings.Trim(strings.TrimSpace(line), `(),"`); item != "" {
			return item
		}
	}
	return ""
}

// fromRegistry reads what `reg query /s /f PreferredUILanguages` prints. The
// languages the user picked come before those of the machine. Several are
// separated by a literal \0.
func fromRegistry(out string) string {
	found := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) >= 3 && strings.HasPrefix(f[1], "REG_") {
			found[f[0]], _, _ = strings.Cut(f[2], `\0`)
		}
	}
	if tag := found["PreferredUILanguages"]; tag != "" {
		return tag
	}
	return found["MachinePreferredUILanguages"]
}
