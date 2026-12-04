// Package report renders the application's printable reports.
//
// The daily report is laid out as HTML + CSS and printed by a headless
// Chromium (see chrome.go), which means the printed output reuses the same
// colour palette and typography as the application itself rather than a
// hand-maintained second copy of it. Everything user-supplied is interpolated
// through html/template, so issue text is escaped rather than trusted.
package report

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/HalefS/lira/internal/data"
)

//go:embed templates/base.css templates/consumables.html templates/daily.html templates/rota.html templates/support.html templates/attendance.xlsx
var templateFS embed.FS

// baseCSSMarker is where each report template puts its shared stylesheet.
//
// It is deliberately NOT a Go template action. Injecting the CSS as {{.CSS}}
// drops html/template's escaper into a CSS context it cannot later resolve, and
// every `style="background:{{.Color}}"` in the document then fails to parse
// with "appears in an ambiguous context within a URL". Substituting the text
// into the template *source* before parsing keeps the escaper's view of the
// document identical to a hand-written one, and keeps the shared stylesheet in
// a single file so the two reports cannot drift apart.
const baseCSSMarker = "{{BASE_CSS}}"

// templateFuncs are the helpers the templates call. cicon/citone resolve a
// consumable icon key to its drawing and colour family.
var templateFuncs = template.FuncMap{
	"cicon":  func(key string) template.HTML { svg, _ := consumableIconFor(key); return svg },
	"citone": func(key string) string { _, tone := consumableIconFor(key); return tone },
}

var (
	dailyTemplate       = mustLoadTemplate("templates/daily.html")
	consumablesTemplate = mustLoadTemplate("templates/consumables.html")
	attendanceTemplate  = mustLoadTemplate("templates/rota.html")
	supportTemplate     = mustLoadTemplate("templates/support.html")
)

func mustLoadTemplate(name string) *template.Template {
	src := mustReadTemplate(name)
	if !strings.Contains(src, baseCSSMarker) {
		panic("report: " + name + " is missing the " + baseCSSMarker + " placeholder")
	}
	src = strings.ReplaceAll(src, baseCSSMarker, mustReadTemplate("templates/base.css"))
	return template.Must(template.New(name).Funcs(templateFuncs).Parse(src))
}

func mustReadTemplate(name string) string {
	b, err := templateFS.ReadFile(name)
	if err != nil {
		// The file is embedded at compile time, so a failure here means the
		// build itself is broken rather than anything a caller can handle.
		panic("report: reading embedded template " + name + ": " + err.Error())
	}
	return string(b)
}

// The application's light-theme palette (the CSS custom properties in the UI's
// :root block). Declared here so the printed report is generated from the same
// values the screen uses; when one of these changes, it changes in both.
const (
	colBlue    = "#1769AA"
	colTeal    = "#1D9E75"
	colAmber   = "#D88A18"
	colGreen   = "#2E8B57"
	colRed     = "#D94B4B"
	colGray    = "#7A8490"
	colGray600 = "#4B5563"
	colGray900 = "#17202A"
)

// avatarPalette mirrors the five .av-N avatar colours the UI assigns by
// avatar_idx, so a technician's initials are the same colour on paper as on
// screen.
var avatarPalette = [5][2]string{
	{"#E8F2FC", "#1769AA"},
	{"#E1F5EE", "#1D9E75"},
	{"#EEF2FF", "#3730A3"},
	{"#FFF4DF", "#D88A18"},
	{"#FDF2F8", "#9D174D"},
}

// fallbackTypeColors is used when an issue's type is no longer in the
// catalog, so its stored color can't be looked up. Keyed by the names the UI
// ships with.
var fallbackTypeColors = map[string]string{
	"Door":     "#1769AA",
	"Internet": "#1D9E75",
	"Hardware": "#D88A18",
	"TV":       "#9D174D",
	"AC":       "#3730A3",
	"Phone":    "#854F0B",
	"Other":    "#4B5563",
}

// unknownTypeColor is the last resort, for a type that is neither in the
// catalog nor one of the built-in names.
const unknownTypeColor = "#4B5563"

// maxTechBars bounds the technician column so a large team can't stretch the
// summary grid over a whole page. The remainder is reported as a count rather
// than silently dropped.
const maxTechBars = 15

// statCard is one figure in the summary grid.
type statCard struct {
	Label string
	Value string
	Sub   string
	Color string
}

// typeBar is one row of the "issues by type" chart.
type typeBar struct {
	Name  string
	Color string
	Count int
	Pct   float64
}

// dayBar is one column of the "issues by day" chart. It is only produced for
// a period of more than one day: a single-day report already has its date in
// the header and a one-column chart would say nothing.
type dayBar struct {
	DayNum  string
	Label   string
	Weekday string
	Count   int
	Height  float64
	Empty   bool
}

// techBar is one row of the "by technician" chart.
type techBar struct {
	Name       string
	Initials   string
	AvatarBG   string
	AvatarFG   string
	Count      int
	Pct        float64
	Overflow   int
	IsOverflow bool
}

// issueRow is one line of an issue table, with everything the template needs
// already resolved so the template stays free of logic.
type issueRow struct {
	Location      string
	Date          string
	Type          string
	TypeColor     string
	Problem       string
	Resolution    string
	Time          string
	Status        string
	StatusClass   string
	Tech          string
	Initials      string
	AvatarBG      string
	AvatarFG      string
	FalsePositive bool
}

// reportView is the whole template's data.
type reportView struct {
	Title       string
	Date        string
	DateLong    string
	FilterLabel string
	GeneratedAt string
	Summary     []statCard
	Types       []typeBar
	Techs       []techBar
	Days        []dayBar
	ShowDays    bool
	CompactDays bool
	AptIssues   []issueRow
	DeptIssues  []issueRow
	TotalIssues int
	Empty       bool
}

// dailyView is retained as an alias so existing callers and tests keep compiling.
type dailyView = reportView

// RenderDailyHTML renders the daily report as a standalone HTML document.
func RenderDailyHTML(r *data.Report) (string, error) {
	return RenderReportHTML(r, "Daily Report")
}

// RenderMonthlyHTML renders a calendar month's report.
func RenderMonthlyHTML(r *data.Report) (string, error) {
	return RenderReportHTML(r, "Monthly Report")
}

// RenderRangeHTML renders an arbitrary range's report.
func RenderRangeHTML(r *data.Report) (string, error) {
	return RenderReportHTML(r, "Range Report")
}

// RenderReportHTML renders a report as a standalone HTML document. `title` is the
// document's own name and is NOT derived from the period, because the period is
// printed separately as DateLong and the title has to be one of those three words
// in every language the template is shipped in.
func RenderReportHTML(r *data.Report, title string) (string, error) {
	if r == nil {
		return "", fmt.Errorf("report: nil report")
	}

	var buf bytes.Buffer
	if err := dailyTemplate.Execute(&buf, newReportView(r, title)); err != nil {
		return buf.String(), fmt.Errorf("report: rendering report template: %w", err)
	}
	return buf.String(), nil
}

// reportStatusLabel is the printable form of the filter echoed on data.Report.
// The PDF is a standalone document: without this it could show a filtered set
// of figures while looking exactly like the unfiltered report.
func reportStatusLabel(status string) string {
	switch status {
	case "pending":
		return "Open / pending"
	case "ok":
		return "Resolved"
	default:
		return "All statuses"
	}
}

func newReportView(r *data.Report, title string) reportView {
	s := r.Summary

	fpCount := s.FalsePositives
	realCount := s.TotalIssues - fpCount
	fpRate := 0
	if s.TotalIssues > 0 {
		fpRate = int(math.Round(float64(fpCount) / float64(s.TotalIssues) * 100))
	}

	// Date and DateLong describe the PERIOD, not a single day.
	//
	// A single-day report says "Monday, 2 January 2006". A multi-day report says
	// "01 Oct 2026 - 31 Oct 2026" in the same slot, because the template has one
	// line for this and the reader needs to know what the period was. Reusing the
	// single-day format for a range would print "Monday, 1 October 2026" and
	// silently imply the report covered one day.
	fromDate := r.FromDate
	if fromDate == "" {
		fromDate = r.Date
	}
	toDate := r.ToDate
	if toDate == "" {
		toDate = fromDate
	}

	dateLong := fromDate
	if fromDate == toDate {
		if t, err := time.Parse("2006-01-02", fromDate); err == nil {
			dateLong = t.Format("Monday, 2 January 2006")
		}
	} else {
		if f, err := time.Parse("2006-01-02", fromDate); err == nil {
			if t, err := time.Parse("2006-01-02", toDate); err == nil {
				dateLong = f.Format("2 Jan 2006") + " - " + t.Format("2 Jan 2006")
			}
		}
	}

	days, showDays, compactDays := dayBars(r)

	return reportView{
		Title:       title,
		Date:        fromDate,
		DateLong:    dateLong,
		FilterLabel: reportStatusLabel(r.StatusFilter),
		GeneratedAt: r.GeneratedAt.Format("2 Jan 2006, 15:04"),
		TotalIssues: s.TotalIssues,
		Empty:       s.TotalIssues == 0,
		Days:        days,
		ShowDays:    showDays,
		CompactDays: compactDays,
		Summary: []statCard{
			{"Total issues", itoa(s.TotalIssues), "Apartments + departments", colBlue},
			{"Resolved", itoa(s.Resolved), pct(s.ResolutionRate) + " resolution rate", colGreen},
			{"Pending", itoa(s.Pending), "Still open", colAmber},
			{"Avg. time", trimFloat(s.AvgMinutes) + " min", "Per issue", colTeal},
			{"Total time", itoa(s.TotalMinutes) + " min", "All issues combined", colBlue},
			{"Fastest fix", itoa(s.FastestMinutes) + " min", "Quickest resolution", colGreen},
			{"Slowest fix", itoa(s.SlowestMinutes) + " min", "Longest resolution", colAmber},
			{"Apt. issues", itoa(s.AptIssues), "Apartments", colBlue},
			{"Dept. issues", itoa(s.DeptIssues), "Departments", colTeal},
			{"False positives", itoa(fpCount), "Nothing was wrong", colAmber},
			{"False positive rate", itoa(fpRate) + "%", "Of all issues logged", colAmber},
			{"Real issues", itoa(realCount), "Something was wrong", colGreen},
		},
		Types:      typeBars(r),
		Techs:      techBars(r),
		AptIssues:  issueRows(r.AptIssues, r.TypeColors),
		DeptIssues: issueRows(r.DeptIssues, r.TypeColors),
	}
}

// dayBars builds the per-day activity chart for a multi-day period.
//
// It counts the SAME issue rows the tables print, using the same
// COALESCE(started_at, created_at) rule as issueDate, so a bar can never
// disagree with the rows below it. It is a presentation grouping, not a new
// aggregate: no database query and no report calculation changes.
//
// The chart is omitted for a single day (nothing to compare) and for periods
// longer than a month (a bar per day would be unreadable at A4 width).
func dayBars(r *data.DailyReport) ([]dayBar, bool, bool) {
	from, err := time.Parse("2006-01-02", r.FromDate)
	if err != nil {
		return nil, false, false
	}
	to, err := time.Parse("2006-01-02", r.ToDate)
	if err != nil {
		to = from
	}
	if to.Before(from) {
		from, to = to, from
	}
	days := int(to.Sub(from).Hours()/24) + 1
	if days < 2 || days > 31 {
		return nil, false, false
	}

	counts := make(map[string]int, days)
	for _, list := range [][]*data.Issue{r.AptIssues, r.DeptIssues} {
		for _, i := range list {
			if i == nil {
				continue
			}
			d := i.CreatedAt
			if i.StartedAt != nil {
				d = *i.StartedAt
			}
			if d.IsZero() {
				continue
			}
			counts[d.Format("2006-01-02")]++
		}
	}

	max := 0
	for _, c := range counts {
		if c > max {
			max = c
		}
	}

	bars := make([]dayBar, 0, days)
	for i := 0; i < days; i++ {
		d := from.AddDate(0, 0, i)
		c := counts[d.Format("2006-01-02")]
		h := 0.0
		if c > 0 && max > 0 {
			h = float64(c) / float64(max) * 100
			if h < 3 {
				h = 3 // a logged day must still show a visible sliver
			}
		}
		bars = append(bars, dayBar{
			DayNum:  d.Format("02"),
			Label:   d.Format("2 Jan"),
			Weekday: d.Format("Mon"),
			Count:   c,
			Height:  h,
			Empty:   c == 0,
		})
	}
	return bars, true, days > 7
}

// typeBars turns the by-type counts into chart rows, tallest first. The bar
// widths are relative to the largest count, so the chart always fills its
// column instead of leaving a gap when the numbers are small.
func typeBars(r *data.DailyReport) []typeBar {
	if len(r.ByType) == 0 {
		return nil
	}

	names := make([]string, 0, len(r.ByType))
	max := 0
	for name, count := range r.ByType {
		names = append(names, name)
		if count > max {
			max = count
		}
	}
	sort.Slice(names, func(i, j int) bool {
		if r.ByType[names[i]] != r.ByType[names[j]] {
			return r.ByType[names[i]] > r.ByType[names[j]]
		}
		return names[i] < names[j]
	})

	bars := make([]typeBar, 0, len(names))
	for _, name := range names {
		bars = append(bars, typeBar{
			Name:  name,
			Color: typeColor(name, r.TypeColors),
			Count: r.ByType[name],
			Pct:   barWidth(r.ByType[name], max),
		})
	}
	return bars
}

// techBars does the same for the per-technician counts, keeping each
// technician's avatar color. Technicians who logged nothing are dropped: they
// say nothing on a printed report, and there can be many of them.
//
// Sorted here rather than trusted to arrive in order — the query already orders
// by count, but a chart that silently depends on its caller's sort order is
// one refactor away from being wrong.
func techBars(r *data.DailyReport) []techBar {
	max := 0
	for _, t := range r.ByTechnician {
		if t.Count > max {
			max = t.Count
		}
	}
	if max == 0 {
		return nil
	}

	sorted := make([]data.TechStat, 0, len(r.ByTechnician))
	for _, t := range r.ByTechnician {
		if t.Count > 0 {
			sorted = append(sorted, t)
		}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Count != sorted[j].Count {
			return sorted[i].Count > sorted[j].Count
		}
		// Ties break on the FULL name, not the shortened one shown on the chart.
		// Two people can share a short name — a father and a son, both "João
		// Santos" — and a sort that could not tell them apart would order the bars
		// by something arbitrary. Sorting on the name that is actually unique costs
		// nothing, since nobody reads it.
		return sorted[i].Name < sorted[j].Name
	})

	bars := make([]techBar, 0, maxTechBars+1)
	for i, t := range sorted {
		if i == maxTechBars {
			bars = append(bars, techBar{Overflow: len(sorted) - maxTechBars, IsOverflow: true})
			break
		}
		bg, fg := avatarColors(t.AvatarIdx)
		// Shortened, and the initials are taken from the SHORTENED name so the two
		// agree. Taking them from the full name would give "JS" for João Silva
		// Santos on a chart labelled "João Santos", which is a different pair of
		// initials from the words printed beside it.
		name := shortName(t.Name)
		bars = append(bars, techBar{
			Name:     name,
			Initials: initials(name),
			AvatarBG: bg,
			AvatarFG: fg,
			Count:    t.Count,
			Pct:      barWidth(t.Count, max),
		})
	}
	return bars
}

// barWidth expresses count as a percentage of the largest count, never zero —
// a logged-but-tiny count should still show a visible sliver.
func barWidth(count, max int) float64 {
	if max <= 0 {
		return 0
	}
	w := float64(count) / float64(max) * 100
	if w < 2 {
		return 2
	}
	return w
}

func issueRows(issues []*data.Issue, typeColors map[string]string) []issueRow {
	rows := make([]issueRow, 0, len(issues))
	for _, i := range issues {
		if i == nil {
			continue
		}
		bg, fg := avatarColors(i.LoggedByIdx)
		rows = append(rows, issueRow{
			Location:      i.Location,
			Date:          issueDate(i),
			Type:          i.Type,
			TypeColor:     typeColor(i.Type, typeColors),
			Problem:       i.Problem,
			Resolution:    orDash(i.Resolution),
			Time:          itoa(i.TimeMinutes) + " min",
			Status:        i.Status,
			StatusClass:   statusClass(i.Status),
			Tech:          i.LoggedByName,
			Initials:      initials(i.LoggedByName),
			AvatarBG:      bg,
			AvatarFG:      fg,
			FalsePositive: i.FalsePositive,
		})
	}
	return rows
}

// issueDate is the day the report attributes an issue to. It uses the same
// COALESCE(started_at, created_at) as GetReport's period filter and sort, so a
// row's printed date can never fall outside the dates printed on the cover.
// The month is spelled rather than numeric because 03/10 is October to a
// European reader and March to an American one, and a report is exactly the
// document somebody reads months later with no other context.
func issueDate(i *data.Issue) string {
	d := i.CreatedAt
	if i.StartedAt != nil {
		d = *i.StartedAt
	}
	if d.IsZero() {
		return "—"
	}
	return d.Format("02 Jan")
}

// typeColor resolves the color a type is drawn in: the manager's stored choice
// when it is a usable hex value, otherwise the built-in name match.
//
// The hex check is not defensive padding. Rows created before colors became
// editable (migration 000009) hold CSS class names such as "badge-door", and
// a manager only replaces those by opening the color picker, so an untouched
// legacy row must fall back rather than emit an invalid color.
func typeColor(name string, colors map[string]string) string {
	if c, ok := colors[name]; ok && isHexColor(c) {
		return c
	}
	if c, ok := fallbackTypeColors[name]; ok {
		return c
	}
	return unknownTypeColor
}

func isHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, c := range s[1:] {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}

func avatarColors(idx int) (bg, fg string) {
	if idx < 0 {
		idx = 0
	}
	p := avatarPalette[idx%len(avatarPalette)]
	return p[0], p[1]
}

func statusClass(status string) string {
	if status == "Ok" {
		return "ok"
	}
	return "pending"
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

// initials mirrors the UI's Avatar: the first letter of each word, at most
// two, upper-cased.
func initials(name string) string {
	var letters []rune
	for _, word := range strings.Fields(name) {
		if len(letters) == 2 {
			break
		}
		letters = append(letters, []rune(word)[0])
	}
	return strings.ToUpper(string(letters))
}

// shortName is the display form of an account name: the first word and the LAST
// word, and nothing in between.
//
// WHY IT EXISTS, and why only some reports call it: the rota and the attendance
// workbook show the whole name, because both are statements about WHO worked —
// in a grid of people against days, and in a document somebody signs. Every other
// screen and report shows a name as attribution: who logged this, who solved it,
// who is assigned. There the shortest form that still identifies the person is the
// right one, and "João Silva Santos" reads better as "João Santos" in a bar chart
// than as all three words.
//
// FIRST AND LAST, NOT FIRST AND SECOND. The rule is "name and last surname", and
// the second word is not a surname in general — it is whatever happens to sit in
// the middle.
//
// A SINGLE WORD IS RETURNED UNCHANGED, and deliberately: there is no surname to
// keep, and doubling it would be worse than saying nothing.
//
// IT IS THE SAME RULE AS shortName in cmd/api/ui/src/app/ui.jsx, and that
// duplication is unavoidable rather than convenient — Go cannot call into the
// browser. The two must agree, or a person's name is spelled two different ways in
// a report and on the screen it came from. The attendance workbook is the export
// that deliberately does NOT call this; attendance.go passes m.Name straight
// through.
func shortName(name string) string {
	parts := strings.Fields(name)
	if len(parts) < 2 {
		return name
	}
	return parts[0] + " " + parts[len(parts)-1]
}

func itoa(n int) string { return fmt.Sprintf("%d", n) }

func pct(f float64) string { return fmt.Sprintf("%.0f%%", f) }

// trimFloat drops a trailing ".0" so an average of exactly 12 minutes reads
// "12" rather than "12.0".
func trimFloat(f float64) string {
	s := fmt.Sprintf("%.1f", f)
	return strings.TrimSuffix(s, ".0")
}
