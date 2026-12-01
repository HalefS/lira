package report

import (
	"strings"
	"testing"
	"time"

	"github.com/HalefS/lira/internal/data"
)

// A printed report must say which status set it describes. Without this a
// pending-only PDF would look identical to the unfiltered one and be easy to
// file under the wrong name.
func TestReportHTMLShowsStatusFilter(t *testing.T) {
	r := &data.Report{
		FromDate:     "2026-10-01",
		ToDate:       "2026-10-01",
		GeneratedAt:  time.Date(2026, time.October, 1, 9, 0, 0, 0, time.UTC),
		StatusFilter: "pending",
	}
	html, err := RenderDailyHTML(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "Status: Open / pending") {
		t.Error("the printed report did not label the open / pending filter")
	}
}

func TestTypeColorPrefersStoredHex(t *testing.T) {
	colors := map[string]string{"Door": "#123456", "Internet": "#ABCDEF"}
	tests := []struct {
		name string
		want string
	}{
		{"Door", "#123456"},
		{"Internet", "#ABCDEF"},
	}
	for _, tc := range tests {
		if got := typeColor(tc.name, colors); got != tc.want {
			t.Errorf("typeColor(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Rows created before issue-type colors became editable (migration 000009)
// hold CSS class names, and nothing rewrites them until a manager opens the
// color picker. Those must fall back rather than be emitted as a color.
func TestTypeColorFallsBackForLegacyAndUnknown(t *testing.T) {
	colors := map[string]string{
		"Door":     "badge-door",
		"Internet": "#1D9E75",
		"TV":       "",
		"AC":       "not-a-color",
	}
	tests := []struct{ name, want string }{
		{"Door", "#1769AA"},          // legacy class -> the built-in Door color
		{"Internet", "#1D9E75"},      // valid hex -> used as-is
		{"TV", "#9D174D"},            // empty -> built-in
		{"AC", "#3730A3"},            // garbage -> built-in
		{"Boiler", unknownTypeColor}, // neither stored nor built-in
	}
	for _, tc := range tests {
		if got := typeColor(tc.name, colors); got != tc.want {
			t.Errorf("typeColor(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestIsHexColor(t *testing.T) {
	valid := []string{"#000000", "#ffffff", "#1769AA", "#1d9e75"}
	invalid := []string{"", "#fff", "1769AA", "#1769A", "#1769AAG", "badge-door", "#17 69AA"}
	for _, s := range valid {
		if !isHexColor(s) {
			t.Errorf("isHexColor(%q) = false, want true", s)
		}
	}
	for _, s := range invalid {
		if isHexColor(s) {
			t.Errorf("isHexColor(%q) = true, want false", s)
		}
	}
}

func TestInitials(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Ana GonÃ§alves", "AG"},
		{"Carla Menezes", "CM"},
		{"Cher", "C"},
		{"  Bruno   SÃ¡  ", "BS"},
		{"Pedro Maria Silva Costa", "PM"},
		{"", ""},
	}
	for _, tc := range tests {
		if got := initials(tc.in); got != tc.want {
			t.Errorf("initials(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// The printed date must be the day the report itself uses to place the row:
// started_at when there is one, created_at otherwise. Showing created_at
// unconditionally would print a day outside the report's cover for an issue
// logged before midnight and started after it.
func TestIssueDateUsesTheReportsDay(t *testing.T) {
	started := time.Date(2026, 10, 3, 22, 15, 0, 0, time.Local)
	created := time.Date(2026, 10, 4, 1, 30, 0, 0, time.Local)

	if got := issueDate(&data.Issue{CreatedAt: created, StartedAt: &started}); got != "03 Oct" {
		t.Errorf("issueDate with a start = %q, want %q", got, "03 Oct")
	}
	if got := issueDate(&data.Issue{CreatedAt: created}); got != "04 Oct" {
		t.Errorf("issueDate without a start = %q, want %q", got, "04 Oct")
	}
	if got := issueDate(&data.Issue{}); got != "—" {
		t.Errorf("issueDate with no timestamps = %q, want an em dash", got)
	}
}

// Both issue tables must carry the Date column, not just the one the daily
// report happens to show first.
func TestRenderedReportHasDateColumn(t *testing.T) {
	r := sampleReport()
	r.AptIssues[0].CreatedAt = time.Date(2026, 11, 6, 1, 58, 0, 0, time.Local)

	html, err := RenderDailyHTML(r)
	if err != nil {
		t.Fatalf("RenderDailyHTML: %v", err)
	}
	if got := strings.Count(html, "<th>Date</th>"); got != 2 {
		t.Errorf("rendered report has %d Date headers, want 2 (apartment and department tables)", got)
	}
	if !strings.Contains(html, `<td class="cell-date">06 Nov</td>`) {
		t.Error("rendered report does not carry the issue date into its cell")
	}
}

// avatarColors indexes a fixed palette, so a large or negative avatar_idx must
// wrap rather than panic — it comes straight from the database.
func TestAvatarColorsWraps(t *testing.T) {
	for _, idx := range []int{-3, -1, 0, 1, 4, 5, 12} {
		bg, fg := avatarColors(idx)
		if bg == "" || fg == "" {
			t.Errorf("avatarColors(%d) = (%q, %q), want both set", idx, bg, fg)
		}
	}
	// The palette is five entries, so index 5 must equal index 0.
	five, _ := avatarColors(5)
	zero, _ := avatarColors(0)
	if five != zero {
		t.Errorf("avatarColors(5) = %q, want it to wrap to avatarColors(0) = %q", five, zero)
	}
}

func TestStatusClass(t *testing.T) {
	if got := statusClass("Ok"); got != "ok" {
		t.Errorf("statusClass(\"Ok\") = %q, want \"ok\"", got)
	}
	if got := statusClass("Pending"); got != "pending" {
		t.Errorf("statusClass(\"Pending\") = %q, want \"pending\"", got)
	}
}

func TestOrDash(t *testing.T) {
	if got := orDash("   "); got != "—" {
		t.Errorf("orDash(blank) = %q, want an em dash", got)
	}
	if got := orDash("replaced"); got != "replaced" {
		t.Errorf("orDash(%q) = %q, want it unchanged", "replaced", got)
	}
}

func TestBarWidthNeverZero(t *testing.T) {
	if got := barWidth(1, 100); got != 2 {
		t.Errorf("barWidth(1, 100) = %v, want the 2%% floor so a real count stays visible", got)
	}
	if got := barWidth(50, 100); got != 50 {
		t.Errorf("barWidth(50, 100) = %v, want 50", got)
	}
	if got := barWidth(5, 0); got != 0 {
		t.Errorf("barWidth with no maximum = %v, want 0", got)
	}
}

// Bars must be ordered by count, with the busiest type and technician first.
func TestChartsAreSortedByCountDesc(t *testing.T) {
	r := &data.DailyReport{
		ByType: map[string]int{"Door": 2, "TV": 9, "AC": 5},
		ByTechnician: []data.TechStat{
			{Name: "Low", Count: 1},
			{Name: "High", Count: 7},
			{Name: "None", Count: 0},
		},
	}
	types := typeBars(r)
	if len(types) != 3 || types[0].Name != "TV" || types[2].Name != "Door" {
		t.Errorf("typeBars order = %v, want TV, AC, Door", names(types))
	}
	techs := techBars(r)
	// The zero-count technician is dropped from a printed report.
	if len(techs) != 2 || techs[0].Name != "High" {
		t.Errorf("techBars = %v, want High first and the empty technician dropped", techNames(techs))
	}
}

func TestTechBarsReportOverflow(t *testing.T) {
	var techs []data.TechStat
	for i := 0; i < maxTechBars+4; i++ {
		techs = append(techs, data.TechStat{Name: "T", Count: i + 1})
	}
	bars := techBars(&data.DailyReport{ByTechnician: techs})
	last := bars[len(bars)-1]
	if !last.IsOverflow || last.Overflow != 4 {
		t.Errorf("overflow row = %+v, want IsOverflow with a count of 4", last)
	}
}

func names(bars []typeBar) []string {
	out := make([]string, len(bars))
	for i, b := range bars {
		out[i] = b.Name
	}
	return out
}

func techNames(bars []techBar) []string {
	out := make([]string, len(bars))
	for i, b := range bars {
		out[i] = b.Name
	}
	return out
}

func sampleReport() *data.DailyReport {
	return &data.DailyReport{
		Date:        "2026-09-26",
		GeneratedAt: time.Date(2026, 9, 26, 18, 42, 0, 0, time.UTC),
		Summary: data.ReportSummary{
			TotalIssues: 3, AptIssues: 2, DeptIssues: 1,
			Resolved: 2, Pending: 1, ResolutionRate: 66.7,
			AvgMinutes: 30, TotalMinutes: 90,
			FastestMinutes: 10, SlowestMinutes: 50, FalsePositives: 1,
		},
		ByType:       map[string]int{"Door": 2, "TV": 1},
		ByMode:       map[string]int{"apt": 2, "dept": 1},
		ByStatus:     map[string]int{"Ok": 2, "Pending": 1},
		TypeColors:   map[string]string{"Door": "#1769AA", "TV": "#9D174D"},
		ByTechnician: []data.TechStat{{UserID: 2, Name: "Ana GonÃ§alves", AvatarIdx: 0, Count: 2}},
		AptIssues: []*data.Issue{
			{
				ID: 1, Location: "101", Type: "Door",
				Problem: "Reader beeping", Resolution: "Replaced",
				TimeMinutes: 20, Status: "Ok", LoggedByName: "Ana GonÃ§alves",
			},
			{
				ID: 2, Location: "102", Type: "TV",
				Problem: "No picture", Resolution: "",
				TimeMinutes: 70, Status: "Pending", LoggedByName: "Ana GonÃ§alves",
				FalsePositive: true,
			},
		},
		DeptIssues: []*data.Issue{
			{ID: 3, Location: "Reception", Type: "Door", Problem: "Bell stuck",
				Resolution: "Cleared", TimeMinutes: 15, Status: "Ok", LoggedByName: "Ana GonÃ§alves"},
		},
	}
}

func TestRenderDailyHTML(t *testing.T) {
	html, err := RenderDailyHTML(sampleReport())
	if err != nil {
		t.Fatalf("RenderDailyHTML: %v", err)
	}

	for _, want := range []string{
		"LIRA Daily Report",           // document title
		"Saturday, 26 September 2026", // long date, not the raw YYYY-MM-DD
		"@page",                       // print stylesheet present
		"Apartment issues",            // both tables
		"Department issues",
		"Reception",      // a department row made it through
		"101",            // an apartment row
		"FALSE POSITIVE", // the flagged row is marked
		"#1769AA",        // the stored type color
		"2",              // totals reached the template
	} {
		if !strings.Contains(html, want) {
			t.Errorf("rendered HTML is missing %q", want)
		}
	}

	// An unresolved issue shows an em dash rather than an empty cell.
	if !strings.Contains(html, "—") {
		t.Error("rendered HTML has no em dash for the missing resolution")
	}
}

func TestRenderDailyHTMLEscapesIssueText(t *testing.T) {
	r := sampleReport()
	// Issue text is typed by technicians and must never reach the document as
	// markup — html/template is what guarantees that.
	r.AptIssues[0].Problem = `<script>alert("x")</script>`
	r.AptIssues[0].Location = `A"B&C`

	html, err := RenderDailyHTML(r)
	if err != nil {
		t.Fatalf("RenderDailyHTML: %v", err)
	}
	if strings.Contains(html, "<script>alert") {
		t.Error("issue text was embedded unescaped")
	}
	if !strings.Contains(html, "&lt;script&gt;") {
		t.Error("issue text was not HTML-escaped")
	}
}

func TestRenderDailyHTMLEmptyReport(t *testing.T) {
	html, err := RenderDailyHTML(&data.DailyReport{
		Date:        "2026-09-26",
		GeneratedAt: time.Now(),
		TypeColors:  map[string]string{},
	})
	if err != nil {
		t.Fatalf("RenderDailyHTML: %v", err)
	}
	if !strings.Contains(html, "No issues were logged") {
		t.Error("an empty report should say so instead of rendering empty tables")
	}
	if strings.Contains(html, "<table") {
		t.Error("an empty report should not render an issue table")
	}
}

func TestRenderDailyHTMLRejectsNil(t *testing.T) {
	if _, err := RenderDailyHTML(nil); err == nil {
		t.Error("RenderDailyHTML(nil) should return an error")
	}
}

func TestNewBrowserRejectsBadPath(t *testing.T) {
	if _, err := NewBrowser("no-such-browser-binary-xyz"); err == nil {
		t.Error("NewBrowser should fail when the configured path does not exist")
	}
	if _, err := NewBrowser("."); err == nil {
		t.Error("NewBrowser should fail when the configured path is a directory")
	}
}

// A quiet day in the per-day chart must never carry the `empty` class.
//
// `.empty` is the report-wide empty-state panel and it carries 12mm of padding.
// A chart column that picks it up gets a min-content width of about 27mm, so
// thirty columns ask Chromium for a document several times wider than A4; the
// print pipeline then shrinks the whole page (and still clips the chart) and
// every other page is silently scaled down with it. The chart uses `zero`
// instead, and this is asserted so the class names cannot drift back together.
func TestEmptyDaysDoNotReuseTheEmptyStateClass(t *testing.T) {
	start := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	r := &data.DailyReport{
		FromDate:    "2026-11-01",
		ToDate:      "2026-11-03",
		GeneratedAt: time.Now(),
		Summary:     data.ReportSummary{TotalIssues: 1, AptIssues: 1, Resolved: 1, ResolutionRate: 100},
		AptIssues: []*data.Issue{{
			ID: 1, Location: "101", Type: "Door", Problem: "Beeping",
			Resolution: "Replaced", TimeMinutes: 5, Status: "Ok",
			LoggedByName: "Ana GonÃ§alves", StartedAt: &start, CreatedAt: start,
		}},
	}

	html, err := RenderDailyHTML(r)
	if err != nil {
		t.Fatalf("RenderDailyHTML: %v", err)
	}
	if !strings.Contains(html, `class="daycol zero"`) {
		t.Error("an empty day should be marked daycol zero")
	}
	if strings.Contains(html, "daycol empty") {
		t.Error("daycol must not reuse the empty-state class")
	}

	css := mustReadTemplate("templates/base.css")
	if strings.Contains(css, ".daycol.empty") {
		t.Error("base.css still styles .daycol.empty; it collides with the empty-state panel")
	}
	if !strings.Contains(css, ".daycol.zero") {
		t.Error("base.css no longer styles the zero-day chart column")
	}
}
