package main

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HalefS/lira/internal/data"
	"github.com/HalefS/lira/internal/report"
)

// A malformed week anchor is refused before any query runs, so it can be
// exercised without a database.
func TestWeeklyConsumablesRejectsMalformedWeek(t *testing.T) {
	app := &application{}

	for _, endpoint := range []string{
		"/v1/reports/consumables/weekly?week=nope",
		"/v1/reports/consumables/weekly.pdf?week=2026-13-45",
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, endpoint, nil)

		switch {
		case strings.HasSuffix(endpoint, ".pdf?week=2026-13-45"):
			app.weeklyConsumablesPDFHandler(w, r)
		default:
			app.weeklyConsumablesReportHandler(w, r)
		}

		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want %d", endpoint, w.Code, http.StatusBadRequest)
		}
		if !strings.Contains(w.Body.String(), "YYYY-MM-DD") {
			t.Errorf("%s: body = %q, want it to name the expected date format", endpoint, w.Body.String())
		}
	}
}

// A missing browser disables the PDF endpoint but not the JSON one, and
// neither should be a 500.
func TestWeeklyConsumablesPDFReportsMissingBrowser(t *testing.T) {
	app := &application{browserErr: report.ErrNoBrowser}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/consumables/weekly.pdf?week=2026-09-26", nil)
	app.weeklyConsumablesPDFHandler(w, r)

	if w.Code != http.StatusNotImplemented {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotImplemented)
	}
	if !strings.Contains(w.Body.String(), "chromium") {
		t.Errorf("body = %q, want it to explain that no browser was found", w.Body.String())
	}
}

// A malformed month is refused before any query runs, so it can be exercised
// without a database. "2026-13" has the right shape but is not a real month,
// so it must be caught by the parse rather than reaching a query.
func TestMonthlyConsumablesRejectsMalformedMonth(t *testing.T) {
	app := &application{}

	for _, endpoint := range []string{
		"/v1/reports/consumables/monthly?month=nope",
		"/v1/reports/consumables/monthly?month=2026-13",
		"/v1/reports/consumables/monthly.pdf?month=2026-09-26",
		"/v1/reports/consumables/monthly.pdf?month=2026-13",
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, endpoint, nil)

		if strings.Contains(endpoint, ".pdf?") {
			app.monthlyConsumablesPDFHandler(w, r)
		} else {
			app.monthlyConsumablesReportHandler(w, r)
		}

		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want %d", endpoint, w.Code, http.StatusBadRequest)
		}
		if !strings.Contains(w.Body.String(), "YYYY-MM") {
			t.Errorf("%s: body = %q, want it to name the expected month format", endpoint, w.Body.String())
		}
	}
}

// A missing browser disables the PDF endpoint but not the JSON one, and
// neither should be a 500.
func TestMonthlyConsumablesPDFReportsMissingBrowser(t *testing.T) {
	app := &application{browserErr: report.ErrNoBrowser}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/consumables/monthly.pdf?month=2026-09", nil)
	app.monthlyConsumablesPDFHandler(w, r)

	if w.Code != http.StatusNotImplemented {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotImplemented)
	}
	if !strings.Contains(w.Body.String(), "chromium") {
		t.Errorf("body = %q, want it to explain that no browser was found", w.Body.String())
	}
}

// An absent month means the current month rather than an error.
func TestReportMonthParamDefaultsToNow(t *testing.T) {
	app := &application{}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/consumables/monthly", nil)

	month, ok := app.reportMonthParam(w, r)
	if !ok {
		t.Fatal("an absent month should be accepted")
	}
	if month.IsZero() {
		t.Error("month should default to now, not the zero time")
	}
	if month.Day() != 1 {
		t.Errorf("month = %s, want the first day of the month", month.Format("2006-01-02"))
	}
}

func TestMonthParamPattern(t *testing.T) {
	valid := []string{"2026-09", "2026-01", "1999-12"}
	invalid := []string{"", "09-2026", "2026/09", "2026-9", "2026-09-26", "yesterday", "2026-09; DROP TABLE issues"}
	for _, s := range valid {
		if !monthParamPattern.MatchString(s) {
			t.Errorf("monthParamPattern should accept %q", s)
		}
	}
	for _, s := range invalid {
		if monthParamPattern.MatchString(s) {
			t.Errorf("monthParamPattern should reject %q", s)
		}
	}
}

// An absent anchor means the current week rather than an error.
func TestReportWeekAnchorDefaultsToNow(t *testing.T) {
	app := &application{}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/consumables/weekly", nil)

	anchor, ok := app.reportWeekAnchor(w, r)
	if !ok {
		t.Fatal("an absent week anchor should be accepted")
	}
	if anchor.IsZero() {
		t.Error("anchor should default to now, not the zero time")
	}
}

func TestDateParamPattern(t *testing.T) {
	valid := []string{"2026-09-26", "2026-01-01", "1999-12-31"}
	invalid := []string{"", "26-09-2026", "2026/09/26", "2026-9-26", "yesterday", "2026-09-26; DROP TABLE issues"}
	for _, s := range valid {
		if !dateParamPattern.MatchString(s) {
			t.Errorf("dateParamPattern should accept %q", s)
		}
	}
	for _, s := range invalid {
		if dateParamPattern.MatchString(s) {
			t.Errorf("dateParamPattern should reject %q", s)
		}
	}
}

func TestContentDisposition(t *testing.T) {
	tests := []struct{ in, want string }{
		{`LIRA-Daily-Report-2026-09-26.pdf`, `attachment; filename="LIRA-Daily-Report-2026-09-26.pdf"`},
		// Anything that could terminate the quoted string early is stripped,
		// so a crafted filename cannot inject extra header parameters.
		{`a"b.pdf`, `attachment; filename="ab.pdf"`},
		{"a\r\nX-Evil: 1.pdf", `attachment; filename="aX-Evil: 1.pdf"`},
		{`a\b.pdf`, `attachment; filename="ab.pdf"`},
	}
	for _, tc := range tests {
		if got := contentDisposition("attachment", tc.in); got != tc.want {
			t.Errorf("contentDisposition(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// The PDF endpoint's guard clauses run before any query, so they are exercised
// here against a zero-value application rather than a live database.
func TestDailyReportPDFRejectsMalformedDate(t *testing.T) {
	app := &application{}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/daily.pdf?date=not-a-date", nil)
	app.dailyReportPDFHandler(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
	if !strings.Contains(w.Body.String(), "YYYY-MM-DD") {
		t.Errorf("body = %q, want it to name the expected date format", w.Body.String())
	}
}

// Monthly and range reports share the daily report's guard shape, so the same
// guard clauses are exercised here. They are separate tests rather than a loop
// because each one names a different parameter and a different format, and a
// loop that hides which one failed is worse than three lines of repetition.
func TestMonthlyReportRejectsMalformedMonth(t *testing.T) {
	app := &application{}

	for _, endpoint := range []string{
		"/v1/reports/monthly?month=nope",
		"/v1/reports/monthly?month=2026-13",
		"/v1/reports/monthly?month=2026-1",
		"/v1/reports/monthly?month=2026-01-01",
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, endpoint, nil)
		app.monthlyReportHandler(w, r)

		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want %d", endpoint, w.Code, http.StatusBadRequest)
		}
		if !strings.Contains(w.Body.String(), "YYYY-MM") {
			t.Errorf("%s: body = %q, want it to name the expected month format", endpoint, w.Body.String())
		}
	}
}

func TestMonthlyReportPDFRejectsMalformedMonth(t *testing.T) {
	app := &application{}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/monthly.pdf?month=not-a-month", nil)
	app.monthlyReportPDFHandler(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
	if !strings.Contains(w.Body.String(), "YYYY-MM") {
		t.Errorf("body = %q, want it to name the expected month format", w.Body.String())
	}
}

func TestMonthlyReportPDFReportsMissingBrowser(t *testing.T) {
	app := &application{browserErr: report.ErrNoBrowser}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/monthly.pdf?month=2026-10", nil)
	app.monthlyReportPDFHandler(w, r)

	if w.Code != http.StatusNotImplemented {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotImplemented)
	}
	if !strings.Contains(w.Body.String(), "chromium") {
		t.Errorf("body = %q, want it to explain that no browser was found", w.Body.String())
	}
}

func TestRangeReportRejectsMalformedRange(t *testing.T) {
	app := &application{}

	cases := []struct {
		endpoint string
		wantCode int
	}{
		{"/v1/reports/range?from=nope&to=2026-10-05", http.StatusBadRequest},
		{"/v1/reports/range?from=2026-10-01", http.StatusBadRequest},
		{"/v1/reports/range?to=2026-10-05", http.StatusBadRequest},
		{"/v1/reports/range?from=2026-10-01&to=2026-13-45", http.StatusBadRequest},
		{"/v1/reports/range?from=2026-10-05&to=2026-10-01", http.StatusBadRequest},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, tc.endpoint, nil)
		app.rangeReportHandler(w, r)
		if w.Code != tc.wantCode {
			t.Errorf("%s: status = %d, want %d", tc.endpoint, w.Code, tc.wantCode)
		}
	}
}

func TestRangeReportRejectsOverLongRange(t *testing.T) {
	app := &application{}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/range?from=2026-01-01&to=2026-06-01", nil)
	app.rangeReportHandler(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
	if !strings.Contains(w.Body.String(), "90 days") {
		t.Errorf("body = %q, want it to name the 90-day limit", w.Body.String())
	}
}

func TestRangeReportPDFRejectsMalformedRange(t *testing.T) {
	app := &application{}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/range.pdf?from=not-a-date&to=2026-10-05", nil)
	app.rangeReportPDFHandler(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
	if !strings.Contains(w.Body.String(), "YYYY-MM-DD") {
		t.Errorf("body = %q, want it to name the expected date format", w.Body.String())
	}
}

func TestRangeReportPDFReportsMissingBrowser(t *testing.T) {
	app := &application{browserErr: report.ErrNoBrowser}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/range.pdf?from=2026-10-01&to=2026-10-05", nil)
	app.rangeReportPDFHandler(w, r)

	if w.Code != http.StatusNotImplemented {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotImplemented)
	}
	if !strings.Contains(w.Body.String(), "chromium") {
		t.Errorf("body = %q, want it to explain that no browser was found", w.Body.String())
	}
}

// A missing browser is a deployment problem, and the rest of the app must keep
// working without one, so this must not be a 500.
func TestDailyReportPDFReportsMissingBrowser(t *testing.T) {
	app := &application{browserErr: report.ErrNoBrowser}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/daily.pdf?date=2026-09-26", nil)
	app.dailyReportPDFHandler(w, r)

	if w.Code != http.StatusNotImplemented {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotImplemented)
	}
	if !strings.Contains(w.Body.String(), "chromium") {
		t.Errorf("body = %q, want it to explain that no browser was found", w.Body.String())
	}
}

// A browser that was named explicitly but did not resolve must report that,
// not send the operator looking for an install that is already there.
// The support report shares the range report's validation idea but not its
// limits: the support page has an "All time" option, so both dates are optional.
func TestSupportReportPDFRangeValidation(t *testing.T) {
	app := &application{browserErr: report.ErrNoBrowser}

	cases := []struct {
		endpoint   string
		wantCode   int
		wantInBody string
	}{
		{"/v1/support-requests/report.pdf?from=nope", http.StatusBadRequest, "YYYY-MM-DD"},
		{"/v1/support-requests/report.pdf?to=2026-13-45", http.StatusBadRequest, "YYYY-MM-DD"},
		{"/v1/support-requests/report.pdf?from=2026-11-17&to=2026-11-01", http.StatusBadRequest, "after"},
		{"/v1/support-requests/report.pdf?status=open", http.StatusBadRequest, "status"},
		// A valid status is accepted, so the missing browser is what stops it.
		{"/v1/support-requests/report.pdf?status=pending", http.StatusNotImplemented, "chromium"},
		// No bounds is the "All time" window, so validation must let it through;
		// the missing browser is what stops it here.
		{"/v1/support-requests/report.pdf", http.StatusNotImplemented, "chromium"},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, tc.endpoint, nil)
		app.supportReportPDFHandler(w, r)

		if w.Code != tc.wantCode {
			t.Errorf("%s: status = %d, want %d", tc.endpoint, w.Code, tc.wantCode)
		}
		if !strings.Contains(w.Body.String(), tc.wantInBody) {
			t.Errorf("%s: body = %q, want it to contain %q", tc.endpoint, w.Body.String(), tc.wantInBody)
		}
	}
}

func TestSupportReportPDFReportsMissingBrowser(t *testing.T) {
	app := &application{browserErr: report.ErrNoBrowser}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/support-requests/report.pdf?from=2026-11-01&to=2026-11-17", nil)
	app.supportReportPDFHandler(w, r)

	if w.Code != http.StatusNotImplemented {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotImplemented)
	}
	if !strings.Contains(w.Body.String(), "chromium") {
		t.Errorf("body = %q, want it to explain that no browser was found", w.Body.String())
	}
}

// The JSON list shares the PDF's status filter and refuses an unknown value
// before the model runs, so a hand-edited URL is a validation error rather than
// a 500. The list uses the shared validator, which answers 422.
func TestSupportRequestListRejectsUnknownStatus(t *testing.T) {
	app := &application{}

	for _, endpoint := range []string{
		"/v1/support-requests?status=nope",
		"/v1/support-requests?from=2026-09-26&to=2026-09-26&status=open",
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, endpoint, nil)
		app.listSupportRequestsHandler(w, r)

		if w.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: status = %d, want %d", endpoint, w.Code, http.StatusUnprocessableEntity)
		}
		if !strings.Contains(w.Body.String(), "status") {
			t.Errorf("%s: body = %q, want it to name the status parameter", endpoint, w.Body.String())
		}
	}
}

func TestDailyReportPDFReportsBadConfiguredBrowser(t *testing.T) {
	app := &application{browserErr: errors.New(`browser "C:\nope\chrome.exe": no such file`)}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/daily.pdf?date=2026-09-26", nil)
	app.dailyReportPDFHandler(w, r)

	if w.Code != http.StatusNotImplemented {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotImplemented)
	}
	if !strings.Contains(w.Body.String(), "configured pdf report browser") {
		t.Errorf("body = %q, want it to blame the configured path", w.Body.String())
	}
}

// ── The attendance sheet ────────────────────────────────────────────────────
//
// The gate is the interesting part. The rota grid itself is PUBLIC, and the
// attendance sheet carries absence kinds on top of it, so a mistake in the
// middleware chain here would publish sick leave. Both refusal paths are asserted
// against a zero-value application, because requireManager answers before any
// query runs.
func TestRotaAttendancePDFRequiresAManager(t *testing.T) {
	app := &application{browserErr: report.ErrNoBrowser}
	endpoint := "/v1/reports/rota/weekly.pdf?week=2026-10-05"

	// Anonymous: the sentinel optionalAuthentication installs for a missing or
	// unparseable token. It has to go in the context explicitly, because
	// contextGetUser panics rather than returning nil -- the real chain always
	// populates it first.
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, endpoint, nil)
	r = app.contextSetUser(r, data.AnonymousUser)
	app.requireAuth(app.requireManager(app.weeklyRotaPDFHandler))(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("anonymous: status = %d, want %d", w.Code, http.StatusUnauthorized)
	}

	// Authenticated but not a manager. This is the one that would have leaked.
	w = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodGet, endpoint, nil)
	r = app.contextSetUser(r, &data.User{Role: "technician"})
	app.requireAuth(app.requireManager(app.weeklyRotaPDFHandler))(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("technician: status = %d, want %d", w.Code, http.StatusForbidden)
	}
}

// The JSON twin carries the same absences, so it takes the same gate.
func TestRotaAttendanceReportRequiresAManager(t *testing.T) {
	app := &application{}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/rota/weekly?week=2026-10-05", nil)
	r = app.contextSetUser(r, &data.User{Role: "technician"})
	app.requireAuth(app.requireManager(app.weeklyRotaReportHandler))(w, r)

	if w.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", w.Code, http.StatusForbidden)
	}
}

// A malformed week anchor is refused before the browser check, so it can be
// exercised without a database.
func TestRotaAttendanceRejectsMalformedWeek(t *testing.T) {
	app := &application{browserErr: report.ErrNoBrowser}

	for _, endpoint := range []string{
		"/v1/reports/rota/weekly?week=nope",
		"/v1/reports/rota/weekly.pdf?week=2026-13-45",
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, endpoint, nil)

		if strings.HasSuffix(endpoint, ".pdf?week=2026-13-45") {
			app.weeklyRotaPDFHandler(w, r)
		} else {
			app.weeklyRotaReportHandler(w, r)
		}

		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want %d", endpoint, w.Code, http.StatusBadRequest)
		}
		if !strings.Contains(w.Body.String(), "YYYY-MM-DD") {
			t.Errorf("%s: body = %q, want it to name the expected date format", endpoint, w.Body.String())
		}
	}
}

// A missing browser is a deployment problem and must not be a 500.
func TestRotaAttendancePDFReportsMissingBrowser(t *testing.T) {
	app := &application{browserErr: report.ErrNoBrowser}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/rota/weekly.pdf?week=2026-10-05", nil)
	app.weeklyRotaPDFHandler(w, r)

	if w.Code != http.StatusNotImplemented {
		t.Errorf("status = %d, want %d", w.Code, http.StatusNotImplemented)
	}
	if !strings.Contains(w.Body.String(), "chromium") {
		t.Errorf("body = %q, want it to explain that no browser was found", w.Body.String())
	}
}

// The workbook carries absence kinds too, so it takes the same manager-only gate.
//
// This endpoint has no browser check, which makes it the one report here where a
// misordered wrapper would not short-circuit anywhere: it would go straight to the
// database and hand out a workbook. That is precisely why it is worth asserting.
func TestRotaAttendanceXLSXRequiresAManager(t *testing.T) {
	app := &application{}
	endpoint := "/v1/reports/rota/weekly.xlsx?week=2026-10-05"
	guarded := app.requireAuth(app.requireManager(app.weeklyRotaXLSXHandler))

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, endpoint, nil)
	r = app.contextSetUser(r, data.AnonymousUser)
	guarded(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("anonymous: status = %d, want %d", w.Code, http.StatusUnauthorized)
	}

	w = httptest.NewRecorder()
	r = httptest.NewRequest(http.MethodGet, endpoint, nil)
	r = app.contextSetUser(r, &data.User{Role: "technician"})
	guarded(w, r)
	if w.Code != http.StatusForbidden {
		t.Errorf("technician: status = %d, want %d", w.Code, http.StatusForbidden)
	}
}

// A malformed week is refused before the model is touched, so this runs without a
// database -- and it must NOT be a 501, which is what a misplaced browser check
// would produce on a machine that happens to lack Chromium.
func TestRotaAttendanceXLSXRejectsMalformedWeek(t *testing.T) {
	app := &application{browserErr: report.ErrNoBrowser}

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/v1/reports/rota/weekly.xlsx?week=not-a-week", nil)
	app.weeklyRotaXLSXHandler(w, r)

	if w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}
	if !strings.Contains(w.Body.String(), "YYYY-MM-DD") {
		t.Errorf("body = %q, want it to name the expected date format", w.Body.String())
	}
}

// The workbook must be downloadable on a server with no browser at all. That is the
// whole reason this endpoint exists separately from the PDF one, so the asymmetry is
// pinned rather than left as a comment.
//
// A zero-value application has nil models, so a handler that gets as far as the
// query panics -- and that panic IS the proof, because it means the browser gate did
// not fire. What must never happen is a 501, so the status is asserted on the
// recorder with the panic recovered.
func TestRotaAttendanceXLSXNeedsNoBrowser(t *testing.T) {
	app := &application{browserErr: report.ErrNoBrowser}

	w := httptest.NewRecorder()
	func() {
		defer func() { _ = recover() }()
		app.weeklyRotaXLSXHandler(w, httptest.NewRequest(http.MethodGet,
			"/v1/reports/rota/weekly.xlsx?week=2026-10-05", nil))
	}()

	if w.Code == http.StatusNotImplemented {
		t.Error("the workbook endpoint must not require a browser; it returned 501")
	}
}

// The PDF endpoint, given the same missing browser and the same valid week, does
// stop at 501. Asserting both halves is what makes the asymmetry above meaningful:
// without this, "the workbook does not return 501" could just mean the test never got
// far enough to tell.
func TestRotaAttendancePDFDoesStopAt501(t *testing.T) {
	app := &application{browserErr: report.ErrNoBrowser}

	w := httptest.NewRecorder()
	app.weeklyRotaPDFHandler(w, httptest.NewRequest(http.MethodGet,
		"/v1/reports/rota/weekly.pdf?week=2026-10-05", nil))

	if w.Code != http.StatusNotImplemented {
		t.Errorf("the PDF endpoint returned %d, want %d -- the contrast the other test relies on is gone",
			w.Code, http.StatusNotImplemented)
	}
}

// An unknown status is refused before a model call or a browser check. The
// reports page only sends the three documented values, but a hand-edited URL
// must not turn into a 500 (or a 501 on a machine without Chromium).
func TestReportStatusRejectsUnknownValue(t *testing.T) {
	app := &application{}

	cases := []struct {
		endpoint string
		handler  http.HandlerFunc
	}{
		{"/v1/reports/daily?status=nope", app.dailyReportHandler},
		{"/v1/reports/daily.pdf?date=2026-10-01&status=nope", app.dailyReportPDFHandler},
		{"/v1/reports/monthly?month=2026-10&status=nope", app.monthlyReportHandler},
		{"/v1/reports/monthly.pdf?month=2026-10&status=nope", app.monthlyReportPDFHandler},
		{"/v1/reports/range?from=2026-10-01&to=2026-10-31&status=nope", app.rangeReportHandler},
		{"/v1/reports/range.pdf?from=2026-10-01&to=2026-10-31&status=nope", app.rangeReportPDFHandler},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, tc.endpoint, nil)
		tc.handler(w, r)

		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want %d", tc.endpoint, w.Code, http.StatusBadRequest)
		}
		if !strings.Contains(w.Body.String(), "status") {
			t.Errorf("%s: body = %q, want it to name the status parameter", tc.endpoint, w.Body.String())
		}
	}
}

// httprouter PANICS at construction time when a static segment sits beside a
// wildcard in the same method tree -- which is why /v1/rota/members exists instead
// of /v1/schedule/roster, per the comment in routes.go. The failure mode is a crash
// at boot, not a bad response, so the only place it can be caught cheaply is a test
// that builds the router.
func TestRoutesBuildWithoutPanicking(t *testing.T) {
	defer func() {
		if rec := recover(); rec != nil {
			t.Fatalf("building the router panicked: %v", rec)
		}
	}()
	app := &application{}
	if r := app.routes(); r == nil {
		t.Error("routes() returned nil")
	}
}
