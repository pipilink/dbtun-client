package prep

import (
	"fmt"
	"sort"
	"strings"
)

// Text — report.txt: что ушло в архив и сколько заменено. Настоящих имён в отчёте нет.
func (r *Report) Text(o Options) string {
	var b strings.Builder
	fmt.Fprintf(&b, "dbtun-prep %s pack, run %s\n", o.Version, r.RunID)
	fmt.Fprintf(&b, "key_id %s, region %s\n\n", o.Key.ID(), o.Key.Region)
	fmt.Fprintf(&b, "checks:\n")
	for _, c := range r.Checks {
		if c.RowsIn == 0 && c.RowsOut == 0 {
			fmt.Fprintf(&b, "  %-30s %s\n", c.ID, c.Status)
			continue
		}
		fmt.Fprintf(&b, "  %-30s %-7s rows %d -> %d\n", c.ID, c.Status, c.RowsIn, c.RowsOut)
	}
	kinds := make([]string, 0, len(r.ByKind))
	for k := range r.ByKind {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	fmt.Fprintf(&b, "\nnames replaced by pseudonyms: %d\n", sumKinds(r.ByKind))
	for _, k := range kinds {
		fmt.Fprintf(&b, "  %-3s %d\n", k+"_", r.ByKind[k])
	}
	fmt.Fprintf(&b, "\nSQL texts and plans: aliases %d, strings %d, numbers %d, dates %d, binds %d, comments removed %d\n",
		r.Lex.Aliases, r.Lex.Strings, r.Lex.Numbers, r.Lex.Dates, r.Lex.Binds, r.Lex.Comments)
	fmt.Fprintf(&b, "free text: masked %d\n", r.Masked)
	if len(r.Glued) > 0 {
		fmt.Fprintf(&b, "glued text pieces: %s\n", strings.Join(r.Glued, ", "))
	}
	fmt.Fprintf(&b, "dictionary: %d names, %d hosts; map: %d entries, %d new\n", r.DictNames, r.DictHosts,
		r.MapTotal, r.MapNew)
	if len(r.Dropped) > 0 {
		fmt.Fprintf(&b, "\nmanifest fields not sent: %s\n", strings.Join(r.Dropped, ", "))
	}
	if len(r.Visible) > 0 {
		fmt.Fprintf(&b, "\nvisible by design (equal to keywords or built-in names, 3.3): %d\n", len(r.Visible))
		for _, v := range r.Visible {
			fmt.Fprintf(&b, "  %s\n", v)
		}
	}
	if len(r.Warnings) > 0 {
		fmt.Fprintf(&b, "\nwarnings: table, column and other names found in the output: %d\n", len(r.Warnings))
		for i, w := range r.Warnings {
			if i == 500 {
				fmt.Fprintf(&b, "  ... %d more\n", len(r.Warnings)-500)
				break
			}
			fmt.Fprintf(&b, "  %s\n", w)
		}
	} else {
		fmt.Fprintf(&b, "\nwarnings: none\n")
	}
	if o.Encrypt != nil {
		fmt.Fprintf(&b, "\nencrypted: dbtun-%s.age for the region key %s (only the service of region %s can open it)\n",
			r.RunID, o.Encrypt.Name, o.Encrypt.Region)
	} else {
		fmt.Fprintf(&b, "\nnot encrypted: only dbtun-%s.tar.gz, without a region key\n", r.RunID)
	}
	return b.String()
}
