package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// deleak post-processes emitted task dirs per the Phase-1 review:
//   - strip test-authoring directives from instructions (they collide with
//     overlaid reference tests — the sqlmock redeclaration failure)
//   - extract symbols changed by the fix; if the instruction mentions one,
//     flag it for hand classification (the flag NOMINATES, it does not
//     classify — mechanism language vs behavior language is a human call
//     at n≈30)
//   - write instruction_class into meta.json and task.toml [metadata]

// A blank line or a new bullet ends the previous fragment without making
// it a complete sentence. Punctuation inside filenames and URLs is not a boundary.
var boundaryRe = regexp.MustCompile(`(?m)^[ \t]*(?:[-*+][ \t]+|\r?$)|[.!?]["')\]]*(?:\s+|$)`)
var directiveRe = regexp.MustCompile(`(?is)\b(add|write|include|cover|extend|improve)\b.*\b(test|tests|coverage|sqlmock|mock|suite)\b`)

// mechanism verbs: imperative change-language aimed at internals. Weak
// signal on purpose — nomination only, humans classify.
var mechanismVerbRe = regexp.MustCompile(`(?i)\b(exclude|bind|suppress|strip|redact|gate|derive|serialize|inline|reorder|persist|clamp|anchor|whitelist|denylist|harden|wire|re-?encode|deduplicate|throttle)\b`)

// stripDirectives removes test-authoring sentences from a commit body.
func stripDirectives(body string) string {
	var out strings.Builder
	start := 0
	for _, boundary := range boundaryRe.FindAllStringIndex(body, -1) {
		i, end := boundary[0], boundary[1]
		if !strings.ContainsAny(body[i:end], ".!?") {
			// Keep the bullet with the next sentence, including its indentation.
			out.WriteString(body[start:i])
			start = i
			continue
		}
		if !directiveRe.MatchString(body[start:end]) {
			out.WriteString(body[start:end])
		}
		start = end
	}
	out.WriteString(body[start:])
	return strings.TrimSpace(out.String())
}

type changedLine struct {
	line    int
	removed bool
}

// changedLines returns the post-fix line positions of the lines a diff adds or
// removes. Context lines are skipped: a hunk header names the nearest function
// declared before the hunk, and a hunk carries three context lines before the
// change, so neither can name the symbol the change is in (issue #12). A
// removal points at the next surviving line; the enclosingFunction check uses
// the surviving lines on both sides of it.
func changedLines(diff string) []changedLine {
	var lines []changedLine
	hunkRe := regexp.MustCompile(`^@@ -[0-9]+(?:,[0-9]+)? \+([0-9]+)(?:,[0-9]+)? @@`)
	inHunk := false
	newLine := 0
	for _, line := range strings.Split(diff, "\n") {
		if m := hunkRe.FindStringSubmatch(line); m != nil {
			inHunk = true
			n, err := strconv.Atoi(m[1])
			if err != nil {
				inHunk = false
				continue
			}
			newLine = n
			continue
		}
		if !inHunk {
			continue
		}
		if line == "" {
			continue
		}
		switch line[0] {
		case '+':
			lines = append(lines, changedLine{line: newLine})
			newLine++
		case '-':
			lines = append(lines, changedLine{line: newLine, removed: true})
		case ' ':
			newLine++
		case '\\':
			// "\ No newline at end of file" marks the previous line, not a new one.
		default:
			inHunk = false
		}
	}
	return lines
}

// enclosingSymbols returns the names of the top-level functions and methods
// that cover the changed lines. An added line counts when it is inside a
// function. A removed line counts only when the surviving lines on both sides
// are inside the same function, so deleting a top-level declaration or a
// whole function does not borrow the neighbouring function's name.
func enclosingSymbols(src string, changes []changedLine) []string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "src.go", src, 0)
	if err != nil {
		return nil
	}
	type fnRange struct {
		name       string
		start, end int
	}
	var fns []fnRange
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		if len(fn.Name.Name) <= 3 {
			continue
		}
		fns = append(fns, fnRange{
			name:  fn.Name.Name,
			start: fset.PositionFor(fn.Pos(), false).Line,
			end:   fset.PositionFor(fn.End(), false).Line,
		})
	}
	var names []string
	seen := map[string]bool{}
	for _, c := range changes {
		for _, fn := range fns {
			hit := false
			if c.removed {
				hit = fn.start <= c.line-1 && c.line-1 <= fn.end &&
					fn.start <= c.line && c.line <= fn.end
			} else {
				hit = fn.start <= c.line && c.line <= fn.end
			}
			if hit && !seen[fn.name] {
				seen[fn.name] = true
				names = append(names, fn.name)
			}
		}
	}
	return names
}

// changedSymbols extracts the Go function and method names that enclose the
// lines the fix commit changes in each non-test source file. Symbols come from
// go/parser on the post-fix file, so a change that directly follows another
// function's definition names the function it is in (issue #12).
func changedSymbols(repo, fixSha string, srcFiles []string) ([]string, error) {
	seen := map[string]bool{}
	for _, f := range srcFiles {
		diff, err := git(repo, "show", fixSha, "--", f)
		if err != nil {
			return nil, err
		}
		changes := changedLines(diff)
		if len(changes) == 0 {
			continue
		}
		src, err := git(repo, "show", fixSha+":"+f)
		if err != nil {
			continue
		}
		for _, name := range enclosingSymbols(src, changes) {
			seen[name] = true
		}
	}
	var syms []string
	for s := range seen {
		syms = append(syms, s)
	}
	sort.Strings(syms)
	return syms, nil
}

func runDeleak(root, repo, repoName string) error {
	if err := checkSuite(root); err != nil {
		return err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	type task struct {
		dir  string
		meta Meta
	}
	var tasks []task
	var fixes []string
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		if !e.IsDir() {
			continue
		}
		meta, err := loadMeta(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err // schema-1 metadata: run prospect migrate first
		}
		tasks = append(tasks, task{dir, meta})
		if !slices.Contains(fixes, meta.Fix) {
			fixes = append(fixes, meta.Fix)
		}
	}
	// deleak has no --allow-host-exec, so it must not run the repo's commands.
	repo, cleanup, err := copyCommits(repo, fixes)
	if err != nil {
		return fmt.Errorf("read the suite's fix commits from --repo: %w", err)
	}
	defer cleanup()
	fmt.Printf("%-60s %-8s %s\n", "task", "flagged", "symbols-in-instruction")
	flaggedCount, skipped := 0, 0
	for _, t := range tasks {
		dir, meta := t.dir, t.meta

		// all non-test files the fix changed
		files, err := changedFiles(repo, meta.Fix)
		if err != nil {
			// Keep the metadata: an empty symbol list would clear a leak flag.
			skipped++
			fmt.Printf("%-60s %-8s %s\n", printable(filepath.Base(dir)), "SKIPPED", "fix commit "+meta.Fix+" is not in --repo")
			continue
		}
		var src []string
		for _, f := range files {
			if !strings.HasSuffix(f, "_test.go") {
				src = append(src, f)
			}
		}
		symbols, err := changedSymbols(repo, meta.Fix, src)
		if err != nil {
			return err
		}

		// rewrite instruction.md without directives
		instrPath := filepath.Join(dir, "instruction.md")
		instr, _ := os.ReadFile(instrPath)
		instrText := string(instr)
		if i := strings.Index(instrText, "\n\n"); i >= 0 {
			head := instrText[:i+1] // "# subject\n"
			rest := instrText[i+1:]
			// body sits between the Repository line and the boilerplate line
			lines := strings.Split(rest, "\n")
			var bodyLines []string
			for _, l := range lines {
				if strings.HasPrefix(l, "Repository:") || strings.HasPrefix(l, "Implement the change") ||
					strings.HasPrefix(l, "Your work will be validated") {
					continue
				}
				bodyLines = append(bodyLines, l)
			}
			body := stripDirectives(strings.TrimSpace(strings.Join(bodyLines, "\n")))
			newInstr := fmt.Sprintf("%s\nRepository: `%s` (checked out at a fixed commit in `/app`)\n\n%s\n\nYour work will be validated by hidden verification tests. Do not add tests.\n",
				head, repoName, body)
			if err := os.WriteFile(instrPath, []byte(newInstr), 0o644); err != nil {
				return err
			}
			instrText = newInstr
		}

		// Keep the class when issues ran first or someone set it by hand.
		if meta.InstructionClass == "" {
			meta.InstructionClass = "unclassified"
		}
		meta.ChangedSymbols = symbols
		nominateLeaks(&meta, instrText)
		meta.StagesRun = addStage(meta.StagesRun, "deleak")
		if err := saveMeta(dir, meta); err != nil {
			return err
		}

		flag := "-"
		reason := ""
		if len(meta.LeakSymbols) > 0 {
			flag = "FLAG"
			reason = "symbols: " + strings.Join(meta.LeakSymbols, ",")
		}
		if len(meta.LeakVerbs) > 0 {
			flag = "FLAG"
			if reason != "" {
				reason += "; "
			}
			reason += "verbs: " + strings.Join(lowercaseUnique(meta.LeakVerbs), ",")
		}
		if flag == "FLAG" {
			flaggedCount++
		}
		fmt.Printf("%-60s %-8s %s\n", printable(filepath.Base(dir)), flag, reason)
	}
	if skipped > 0 {
		return fmt.Errorf("%d of %d tasks not checked, their fix commits are not in --repo", skipped, len(tasks))
	}
	recordStage(root, "deleak", "ok", "", map[string]int{"instances": len(tasks), "flagged": flaggedCount})
	fmt.Println("\nclassify each FLAG row by hand: change-spec (names the change) vs bug-report (names the behavior); set instruction_class in meta.json + task.toml accordingly.")
	return nil
}

// nominateLeaks sets the leak fields from the instruction: it is flagged if it
// names one of meta.ChangedSymbols or uses a mechanism verb.
func nominateLeaks(meta *Meta, instruction string) {
	lower := strings.ToLower(instruction)
	meta.LeakSymbols = nil
	for _, s := range meta.ChangedSymbols {
		if strings.Contains(lower, strings.ToLower(s)) {
			meta.LeakSymbols = append(meta.LeakSymbols, s)
		}
	}
	meta.LeakVerbs = mechanismVerbRe.FindAllString(instruction, -1)
	meta.LeakFlag = len(meta.LeakSymbols) > 0 || len(meta.LeakVerbs) > 0
}

func lowercaseUnique(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		l := strings.ToLower(x)
		if !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	sort.Strings(out)
	return out
}
