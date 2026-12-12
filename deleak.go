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

// changedLines returns the post-fix line numbers of the lines a diff adds or
// removes. Context lines are skipped: a hunk header names the nearest function
// declared before the hunk, and a hunk carries three context lines before the
// change, so neither can name the symbol the change is in (issue #12).
func changedLines(diff string) []int {
	var lines []int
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
			lines = append(lines, newLine)
			newLine++
		case '-':
			lines = append(lines, newLine)
		case ' ', '\\':
			newLine++
		default:
			inHunk = false
		}
	}
	return lines
}

// enclosingSymbols returns the names of the top-level functions and methods
// whose bodies cover one of the given post-fix line ranges.
func enclosingSymbols(src string, lines []int) []string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "src.go", src, 0)
	if err != nil {
		return nil
	}
	var names []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		start := fset.Position(fn.Pos()).Line
		end := fset.Position(fn.End()).Line
		for _, ln := range lines {
			if start <= ln && ln <= end {
				names = append(names, fn.Name.Name)
				break
			}
		}
	}
	return names
}

// changedSymbols extracts the Go function and method names that enclose the
// lines the fix commit changes in each non-test source file. Symbols come from
// go/parser on the post-fix file, so a change that directly follows another
// function's definition names the function it is in (issue #12).
func changedSymbols(repo, fixSha string, srcFiles []string) []string {
	seen := map[string]bool{}
	for _, f := range srcFiles {
		diff, err := git(repo, "show", fixSha, "--", f)
		if err != nil {
			continue
		}
		lines := changedLines(diff)
		if len(lines) == 0 {
			continue
		}
		src, err := git(repo, "show", fixSha+":"+f)
		if err != nil {
			continue
		}
		for _, name := range enclosingSymbols(src, lines) {
			seen[name] = true
		}
	}
	var syms []string
	for s := range seen {
		syms = append(syms, s)
	}
	sort.Strings(syms)
	return syms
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
			fmt.Printf("%-60s %-8s %s\n", filepath.Base(dir), "SKIPPED", "fix commit "+meta.Fix+" is not in --repo")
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

		// nomination flag: symbol mention OR mechanism verb
		lower := strings.ToLower(instrText)
		var hits []string
		for _, s := range symbols {
			if strings.Contains(lower, strings.ToLower(s)) {
				hits = append(hits, s)
			}
		}
		verbs := mechanismVerbRe.FindAllString(instrText, -1)
		verbHit := len(verbs) > 0

		meta.InstructionClass = "unclassified"
		meta.LeakFlag = len(hits) > 0 || verbHit
		meta.LeakSymbols = hits
		meta.LeakVerbs = verbs
		meta.ChangedSymbols = symbols
		meta.StagesRun = addStage(meta.StagesRun, "deleak")
		if err := saveMeta(dir, meta); err != nil {
			return err
		}

		flag := "-"
		reason := ""
		if len(hits) > 0 {
			flag = "FLAG"
			reason = "symbols: " + strings.Join(hits, ",")
		}
		if verbHit {
			flag = "FLAG"
			if reason != "" {
				reason += "; "
			}
			reason += "verbs: " + strings.Join(lowercaseUnique(verbs), ",")
		}
		if flag == "FLAG" {
			flaggedCount++
		}
		fmt.Printf("%-60s %-8s %s\n", filepath.Base(dir), flag, reason)
	}
	if skipped > 0 {
		return fmt.Errorf("%d of %d tasks not checked, their fix commits are not in --repo", skipped, len(tasks))
	}
	recordStage(root, "deleak", "ok", "", map[string]int{"instances": len(tasks), "flagged": flaggedCount})
	fmt.Println("\nclassify each FLAG row by hand: change-spec (names the change) vs bug-report (names the behavior); set instruction_class in meta.json + task.toml accordingly.")
	return nil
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
