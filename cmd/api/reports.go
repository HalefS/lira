package main

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/HalefS/lira/internal/data"
	"github.com/HalefS/lira/internal/report"
)

// dateParamPattern matches the "YYYY-MM-DD" the report endpoints accept. It is
// checked here so a malformed date is refused with a message naming the
// parameter, rather than being handed to the database as an internal error.
var dateParamPattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// monthParamPattern matches the "YYYY-MM" a monthly report is anchored on. It is
// checked for the same reason as dateParamPattern above: the month is parsed into
// a date internally, and an unparseable value must not reach that code as though
// it were a date.
var monthParamPattern = regexp.MustCompile(`^\d{4}-\d{2}$`)

// reportStatusParam reads the shared issue-status filter. It is checked here,
// before any model call, so an unknown value is a client error naming the
// parameter rather than an internal error from the data layer. "open" and
// "resolved" are accepted because they are what the filter says on screen;
// the data layer maps them to the stored Pending and Ok values.
func (app *application) reportStatusParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	status := app.readString(r.URL.Query(), "status", "all")
	switch status {
	case "all", "pending", "ok", "open", "resolved":
		return status, true
	default:
		app.errorResponse(w, r, http.StatusBadRequest, "status must be all, pending or ok")
		return "", false
	}
}

// maxReportRangeDays bounds a custom date range. A month is at most 31 days and a
// quarter is 90, so 90 covers the legitimate cases (a quarter, a season, a
// manager's "show me the last three months") while stopping a single request
// from scanning years of issues and rendering a PDF nobody can print. It lives
// here rather than in the data layer because it is a request-size policy, the
// same kind of thing readLimit is.
const maxReportRangeDays = 90

// GET /v1/reports/daily?date=YYYY-MM-DD
func (app *application) dailyReportHandler(w http.ResponseWriter, r *http.Request) {
	date := app.readString(r.URL.Query(), "date", "")
	limit, capped := app.readLimit(r)
	issueType := app.readString(r.URL.Query(), "type", "")
	status, ok := app.reportStatusParam(w, r)
	if !ok {
		return
	}

	rep, err := app.models.Issues.GetReport(date, date, limit, issueType, status)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	app.writeJSON(w, http.StatusOK, envelope{
		"report":       rep,
		"limit":        limit,
		"limit_capped": capped,
	}, nil)
}

// GET /v1/reports/daily.pdf?date=YYYY-MM-DD
//
// The same report, printed. It is laid out as HTML and rendered by a headless
// Chromium (see internal/report), so the page is styled with the
// application's own palette and typography instead of a second, separately
// maintained copy of them.
//
// Readable by any authenticated user, matching the JSON endpoint above.
func (app *application) dailyReportPDFHandler(w http.ResponseWriter, r *http.Request) {
	date := app.readString(r.URL.Query(), "date", "")
	if date != "" && !dateParamPattern.MatchString(date) {
		app.errorResponse(w, r, http.StatusBadRequest, "date must be in YYYY-MM-DD format")
		return
	}
	status, ok := app.reportStatusParam(w, r)
	if !ok {
		return
	}

	// A missing browser is a deployment problem, not a bad request, and the
	// rest of the application works without one — so it is reported as
	// "not implemented" rather than taking the server down at boot.
	if app.browser == nil {
		reason := "no chromium-based browser was found on this server"
		if app.browserErr != nil && !errors.Is(app.browserErr, report.ErrNoBrowser) {
			// The operator named a browser explicitly and it did not resolve,
			// so say that rather than sending them hunting for a missing install.
			reason = "the configured pdf report browser could not be used: " + app.browserErr.Error()
		}
		app.errorResponse(w, r, http.StatusNotImplemented, "pdf reports are unavailable: "+reason)
		return
	}

	// Zero: the printed report takes every issue of the day. The screen version
	// above pages, but a PDF is an archive of the day and capping it would print
	// a document that looks complete and is not.
	issueType := app.readString(r.URL.Query(), "type", "")

	rep, err := app.models.Issues.GetReport(date, date, 0, issueType, status)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	html, err := report.RenderDailyHTML(rep)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	// The request context bounds the browser run, so a client that gives up
	// doesn't leave a Chrome process behind.
	pdf, err := app.browser.Render(r.Context(), html)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", contentDisposition("attachment",
		fmt.Sprintf("LIRA-Daily-Report-%s.pdf", rep.Date)))
	// The document is generated per request from a date the user can change and
	// come back to, so it must never be reused for a different day.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(pdf)))
	w.WriteHeader(http.StatusOK)
	w.Write(pdf)
}

// GET /v1/reports/monthly?month=YYYY-MM
//
// The same report as /v1/reports/daily, aggregated over a calendar month.
// Readable by any authenticated user, matching the daily endpoint.
func (app *application) monthlyReportHandler(w http.ResponseWriter, r *http.Request) {
	month := app.readString(r.URL.Query(), "month", time.Now().Format("2006-01"))
	if !monthParamPattern.MatchString(month) {
		app.errorResponse(w, r, http.StatusBadRequest, "month must be in YYYY-MM format")
		return
	}

	t, err := time.Parse("2006-01", month)
	if err != nil {
		app.errorResponse(w, r, http.StatusBadRequest, "month must be in YYYY-MM format")
		return
	}
	from := t.Format("2006-01-02")
	to := t.AddDate(0, 1, 0).AddDate(0, 0, -1).Format("2006-01-02")

	issueType := app.readString(r.URL.Query(), "type", "")
	status, ok := app.reportStatusParam(w, r)
	if !ok {
		return
	}

	rep, err := app.models.Issues.GetReport(from, to, -1, issueType, status)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	app.writeJSON(w, http.StatusOK, envelope{"report": rep}, nil)
}

// GET /v1/reports/monthly.pdf?month=YYYY-MM
//
// The same report, printed. Readable by any authenticated user.
func (app *application) monthlyReportPDFHandler(w http.ResponseWriter, r *http.Request) {
	month := app.readString(r.URL.Query(), "month", time.Now().Format("2006-01"))
	if !monthParamPattern.MatchString(month) {
		app.errorResponse(w, r, http.StatusBadRequest, "month must be in YYYY-MM format")
		return
	}

	t, err := time.Parse("2006-01", month)
	if err != nil {
		app.errorResponse(w, r, http.StatusBadRequest, "month must be in YYYY-MM format")
		return
	}
	from := t.Format("2006-01-02")
	to := t.AddDate(0, 1, 0).AddDate(0, 0, -1).Format("2006-01-02")

	status, ok := app.reportStatusParam(w, r)
	if !ok {
		return
	}

	if app.browser == nil {
		reason := "no chromium-based browser was found on this server"
		if app.browserErr != nil && !errors.Is(app.browserErr, report.ErrNoBrowser) {
			reason = "the configured pdf report browser could not be used: " + app.browserErr.Error()
		}
		app.errorResponse(w, r, http.StatusNotImplemented, "pdf reports are unavailable: "+reason)
		return
	}

	issueType := app.readString(r.URL.Query(), "type", "")

	rep, err := app.models.Issues.GetReport(from, to, 0, issueType, status)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	html, err := report.RenderMonthlyHTML(rep)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	pdf, err := app.browser.Render(r.Context(), html)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", contentDisposition("attachment",
		fmt.Sprintf("LIRA-Monthly-Report-%s.pdf", month)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(pdf)))
	w.WriteHeader(http.StatusOK)
	w.Write(pdf)
}

// reportDateRange reads and validates the ?from= and ?to= parameters shared by the
// range report endpoints. It returns the validated dates or ok=false after having
// written the error response.
func (app *application) reportDateRange(w http.ResponseWriter, r *http.Request) (string, string, bool) {
	from := app.readString(r.URL.Query(), "from", "")
	to := app.readString(r.URL.Query(), "to", "")
	if from == "" || to == "" {
		app.errorResponse(w, r, http.StatusBadRequest, "from and to must be dates in YYYY-MM-DD format")
		return "", "", false
	}
	if !dateParamPattern.MatchString(from) || !dateParamPattern.MatchString(to) {
		app.errorResponse(w, r, http.StatusBadRequest, "from and to must be dates in YYYY-MM-DD format")
		return "", "", false
	}
	ft, err := time.Parse("2006-01-02", from)
	if err != nil {
		app.errorResponse(w, r, http.StatusBadRequest, "from and to must be dates in YYYY-MM-DD format")
		return "", "", false
	}
	tt, err := time.Parse("2006-01-02", to)
	if err != nil {
		app.errorResponse(w, r, http.StatusBadRequest, "from and to must be dates in YYYY-MM-DD format")
		return "", "", false
	}
	if tt.Before(ft) {
		app.errorResponse(w, r, http.StatusBadRequest, "from must not be after to")
		return "", "", false
	}
	if tt.Sub(ft) > maxReportRangeDays*24*time.Hour {
		app.errorResponse(w, r, http.StatusBadRequest,
			fmt.Sprintf("range must not exceed %d days", maxReportRangeDays))
		return "", "", false
	}
	return from, to, true
}

// GET /v1/reports/range?from=YYYY-MM-DD&to=YYYY-MM-DD
func (app *application) rangeReportHandler(w http.ResponseWriter, r *http.Request) {
	from, to, ok := app.reportDateRange(w, r)
	if !ok {
		return
	}

	issueType := app.readString(r.URL.Query(), "type", "")
	status, statusOK := app.reportStatusParam(w, r)
	if !statusOK {
		return
	}

	rep, err := app.models.Issues.GetReport(from, to, -1, issueType, status)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	app.writeJSON(w, http.StatusOK, envelope{"report": rep}, nil)
}

// GET /v1/reports/range.pdf?from=YYYY-MM-DD&to=YYYY-MM-DD
func (app *application) rangeReportPDFHandler(w http.ResponseWriter, r *http.Request) {
	from, to, ok := app.reportDateRange(w, r)
	if !ok {
		return
	}

	status, statusOK := app.reportStatusParam(w, r)
	if !statusOK {
		return
	}

	if app.browser == nil {
		reason := "no chromium-based browser was found on this server"
		if app.browserErr != nil && !errors.Is(app.browserErr, report.ErrNoBrowser) {
			reason = "the configured pdf report browser could not be used: " + app.browserErr.Error()
		}
		app.errorResponse(w, r, http.StatusNotImplemented, "pdf reports are unavailable: "+reason)
		return
	}

	issueType := app.readString(r.URL.Query(), "type", "")

	rep, err := app.models.Issues.GetReport(from, to, 0, issueType, status)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	html, err := report.RenderRangeHTML(rep)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	pdf, err := app.browser.Render(r.Context(), html)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", contentDisposition("attachment",
		fmt.Sprintf("LIRA-Report-%s-to-%s.pdf", from, to)))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(pdf)))
	w.WriteHeader(http.StatusOK)
	w.Write(pdf)
}

// supportReportRange validates the optional range and status of the
// third-party support report. Unlike the issue reports, an unbounded range is
// legitimate here: the support page opens on "All time", so a missing from or
// to means "no bound". The same goes for a missing status, which means every
// handover rather than only the pending or only the resolved ones.
func (app *application) supportReportRange(w http.ResponseWriter, r *http.Request) (string, string, string, bool) {
	qs := r.URL.Query()
	from := app.readString(qs, "from", "")
	to := app.readString(qs, "to", "")
	for _, value := range []string{from, to} {
		if value == "" {
			continue
		}
		// Shape first for the message, then a real parse: 2026-13-45 has the
		// right shape but would otherwise reach the query as 501-worthy input.
		if !dateParamPattern.MatchString(value) {
			app.errorResponse(w, r, http.StatusBadRequest, "from and to must be dates in YYYY-MM-DD format")
			return "", "", "", false
		}
		if _, err := time.Parse("2006-01-02", value); err != nil {
			app.errorResponse(w, r, http.StatusBadRequest, "from and to must be dates in YYYY-MM-DD format")
			return "", "", "", false
		}
	}
	// YYYY-MM-DD sorts lexicographically, so this is the same test as comparing
	// parsed dates without giving a malformed-but-shaped value a second chance.
	if from != "" && to != "" && from > to {
		app.errorResponse(w, r, http.StatusBadRequest, "from must not be after to")
		return "", "", "", false
	}
	status, ok := data.NormalizeSupportStatusFilter(app.readString(qs, "status", ""))
	if !ok {
		app.errorResponse(w, r, http.StatusBadRequest, "status must be pending or solved")
		return "", "", "", false
	}
	return from, to, status, true
}

// GET /v1/support-requests/report.pdf?from=YYYY-MM-DD&to=YYYY-MM-DD&status=pending|solved
//
// The third-party handovers as a printable report. This is where issues with a
// handover ARE reported: the issue reports leave them out so that a vendor's
// turnaround cannot drag down the team's average resolution time, and this
// document is the other half of that picture rather than a duplicate of it.
//
// Readable by any authenticated user, matching the JSON endpoint it sits beside.
func (app *application) supportReportPDFHandler(w http.ResponseWriter, r *http.Request) {
	from, to, status, ok := app.supportReportRange(w, r)
	if !ok {
		return
	}

	if app.browser == nil {
		reason := "no chromium-based browser was found on this server"
		if app.browserErr != nil && !errors.Is(app.browserErr, report.ErrNoBrowser) {
			reason = "the configured pdf report browser could not be used: " + app.browserErr.Error()
		}
		app.errorResponse(w, r, http.StatusNotImplemented, "pdf reports are unavailable: "+reason)
		return
	}

	rep, err := app.models.SupportRequests.GetReport(from, to, status)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	html, err := report.RenderSupportHTML(rep)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	// The request context bounds the browser run, so a client that gives up
	// doesn't leave a Chrome process behind.
	pdf, err := app.browser.Render(r.Context(), html)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	name := "LIRA-Third-Party-Support"
	switch {
	case from != "" && to != "":
		name += "-" + from + "-to-" + to
	case to != "":
		name += "-until-" + to
	case from != "":
		name += "-from-" + from
	}
	if status != "" {
		name += "-" + status
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", contentDisposition("attachment", name+".pdf"))
	// Generated per request from a range the user chooses, so it must never be
	// reused for a different one.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(pdf)))
	w.WriteHeader(http.StatusOK)
	w.Write(pdf)
}

// GET /v1/reports/consumables/weekly?week=YYYY-MM-DD
//
// The weekly consumables report as JSON. The anchor date may be any day in the
// week; the report covers that day's Monday-to-Sunday window.
func (app *application) weeklyConsumablesReportHandler(w http.ResponseWriter, r *http.Request) {
	anchor, ok := app.reportWeekAnchor(w, r)
	if !ok {
		return
	}

	rep, err := app.models.Consumables.GetWeeklyConsumablesReport(anchor)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	app.writeJSON(w, http.StatusOK, envelope{"report": rep}, nil)
}

// GET /v1/reports/consumables/weekly.pdf?week=YYYY-MM-DD
//
// The same report, printed. Readable by any authenticated user, matching the
// JSON endpoint and the daily report.
func (app *application) weeklyConsumablesPDFHandler(w http.ResponseWriter, r *http.Request) {
	anchor, ok := app.reportWeekAnchor(w, r)
	if !ok {
		return
	}

	if app.browser == nil {
		reason := "no chromium-based browser was found on this server"
		if app.browserErr != nil && !errors.Is(app.browserErr, report.ErrNoBrowser) {
			reason = "the configured pdf report browser could not be used: " + app.browserErr.Error()
		}
		app.errorResponse(w, r, http.StatusNotImplemented, "pdf reports are unavailable: "+reason)
		return
	}

	rep, err := app.models.Consumables.GetWeeklyConsumablesReport(anchor)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	html, err := report.RenderConsumablesHTML(rep)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	// The request context bounds the browser run, so a client that gives up
	// doesn't leave a Chrome process behind.
	pdf, err := app.browser.Render(r.Context(), html)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", contentDisposition("attachment",
		fmt.Sprintf("LIRA-Consumables-Week-%s-to-%s.pdf", rep.FromDate, rep.ToDate)))
	// The document is generated per request from a week the user can step
	// through, so it must never be reused for a different one.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(pdf)))
	w.WriteHeader(http.StatusOK)
	w.Write(pdf)
}

// GET /v1/reports/consumables/monthly?month=YYYY-MM
//
// The same consumables report as the weekly endpoint, aggregated over a
// calendar month. Readable by any authenticated user, matching the JSON and
// PDF endpoints before it.
func (app *application) monthlyConsumablesReportHandler(w http.ResponseWriter, r *http.Request) {
	month, ok := app.reportMonthParam(w, r)
	if !ok {
		return
	}

	rep, err := app.models.Consumables.GetMonthlyConsumablesReport(month)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	app.writeJSON(w, http.StatusOK, envelope{"report": rep}, nil)
}

// GET /v1/reports/consumables/monthly.pdf?month=YYYY-MM
//
// The monthly report, printed with the same layout as the weekly one: only the
// window changes, so there is no second template to keep in step.
func (app *application) monthlyConsumablesPDFHandler(w http.ResponseWriter, r *http.Request) {
	month, ok := app.reportMonthParam(w, r)
	if !ok {
		return
	}

	if app.browser == nil {
		reason := "no chromium-based browser was found on this server"
		if app.browserErr != nil && !errors.Is(app.browserErr, report.ErrNoBrowser) {
			reason = "the configured pdf report browser could not be used: " + app.browserErr.Error()
		}
		app.errorResponse(w, r, http.StatusNotImplemented, "pdf reports are unavailable: "+reason)
		return
	}

	rep, err := app.models.Consumables.GetMonthlyConsumablesReport(month)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	html, err := report.RenderConsumablesHTML(rep)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	// The request context bounds the browser run, so a client that gives up
	// doesn't leave a Chrome process behind.
	pdf, err := app.browser.Render(r.Context(), html)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", contentDisposition("attachment",
		fmt.Sprintf("LIRA-Consumables-Month-%s.pdf", month.Format("2006-01"))))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(pdf)))
	w.WriteHeader(http.StatusOK)
	w.Write(pdf)
}

// GET /v1/reports/rota/weekly?week=YYYY-MM-DD
//
// The weekly attendance sheet as JSON. It exists so the rota page can learn the
// week it is about to print without re-deriving the calendar client-side, which is
// the reason both existing PDF endpoints have a JSON twin.
func (app *application) weeklyRotaReportHandler(w http.ResponseWriter, r *http.Request) {
	anchor, ok := app.scheduleWeekAnchor(w, r)
	if !ok {
		return
	}

	week, err := app.models.Schedule.Week(anchor)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	app.writeJSON(w, http.StatusOK, envelope{"week": week}, nil)
}

// GET /v1/reports/rota/weekly.pdf?week=YYYY-MM-DD
//
// The weekly attendance sheet, printed: the "Folha de Ponto/Turnos" document.
//
// MANAGER ONLY, and that is the document own nature rather than a precaution. The
// sheet ends in "Assinatura do Responsavel", so it is a statement by a named manager
// about hours worked; a technician cannot author that. It also carries absence
// kinds, and PublicKind exists precisely because publishing the word SICK next to a
// named colleague is publishing health information about them -- so the unredacted
// kinds must not reach the public noticeboard that /v1/schedule serves.
//
// A PDF leaves the browser the moment it is downloaded, so the gate has to be the
// one appropriate to the document rather than the one that is convenient at the
// button. Every already-downloadable artefact here has the same property; what
// differs is who is entitled to hold this one.
func (app *application) weeklyRotaPDFHandler(w http.ResponseWriter, r *http.Request) {
	anchor, ok := app.scheduleWeekAnchor(w, r)
	if !ok {
		return
	}

	// Checked before the query, like the two handlers above: a missing Chromium is
	// a deployment problem and answering 501 without touching the database keeps
	// that case cheap and distinguishable from a broken rota.
	if app.browser == nil {
		reason := "no chromium-based browser was found on this server"
		if app.browserErr != nil && !errors.Is(app.browserErr, report.ErrNoBrowser) {
			reason = "the configured pdf report browser could not be used: " + app.browserErr.Error()
		}
		app.errorResponse(w, r, http.StatusNotImplemented, "pdf reports are unavailable: "+reason)
		return
	}

	week, err := app.models.Schedule.Week(anchor)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	html, err := report.RenderAttendanceHTML(week)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	// The request context bounds the browser run, so a client that gives up
	// does not leave a Chrome process behind.
	pdf, err := app.browser.Render(r.Context(), html)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", contentDisposition("attachment",
		fmt.Sprintf("LIRA-Attendance-Sheet-%s-to-%s.pdf",
			week.Week.Start.Time().Format(time.DateOnly),
			week.Week.End.Time().Format(time.DateOnly))))
	// Generated per request from a week a manager can step through, and carrying
	// absence kinds, so it must never sit in a shared cache.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(pdf)))
	w.WriteHeader(http.StatusOK)
	w.Write(pdf)
}

// GET /v1/reports/rota/weekly.xlsx?week=YYYY-MM-DD
//
// The same attendance sheet, as a workbook.
//
// Manager-only for the same reason as the PDF: it carries absence kinds, and a
// technician gets 403 rather than a redacted sheet. See weeklyRotaPDFHandler.
//
// NO browser check, which is the one thing that makes this endpoint different from
// its two siblings. Those end in a PDF because they are meant to be printed; this
// one is meant to be opened in a spreadsheet and filled in by hand. Going through
// the print pipeline would add a Chromium dependency, and with it a 501, to a
// download that needs none -- so a server with no browser installed can still hand
// out the workbook.
//
// The bytes come from the template EMBEDDED in the binary and filled per request.
// There is no file on disk to deploy and no file that can drift from the rota.
func (app *application) weeklyRotaXLSXHandler(w http.ResponseWriter, r *http.Request) {
	anchor, ok := app.scheduleWeekAnchor(w, r)
	if !ok {
		return
	}

	week, err := app.models.Schedule.Week(anchor)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	book, err := report.RenderAttendanceXLSX(week)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", contentDisposition("attachment",
		fmt.Sprintf("LIRA-Folha-de-Ponto-%s-a-%s.xlsx",
			week.Week.Start.Time().Format("02-01-2006"),
			week.Week.End.Time().Format("02-01-2006"))))
	// Generated per request from a week a manager can step through, and carrying
	// absence kinds, so it must never sit in a shared cache.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(book)))
	w.WriteHeader(http.StatusOK)
	w.Write(book)
}

// reportWeekAnchor reads and validates the ?week= anchor shared by both
// consumables report endpoints. An absent anchor means the current week.
//
// It writes the error response itself and reports whether the caller may carry
// on, so both handlers stay a single call at the top.
func (app *application) reportWeekAnchor(w http.ResponseWriter, r *http.Request) (time.Time, bool) {
	raw := r.URL.Query().Get("week")
	if raw == "" {
		return time.Now(), true
	}
	anchor, err := time.ParseInLocation("2006-01-02", raw, time.Local)
	if err != nil {
		app.errorResponse(w, r, http.StatusBadRequest, "week must be a date in YYYY-MM-DD format")
		return time.Time{}, false
	}
	return anchor, true
}

// reportMonthParam reads the ?month=YYYY-MM used by monthly reports. An absent
// month means the current one, so the UI can ask for "this month" without
// having to work out today's date first. It writes the error response itself,
// like reportWeekAnchor, so both handlers stay a single call at the top.
func (app *application) reportMonthParam(w http.ResponseWriter, r *http.Request) (time.Time, bool) {
	raw := app.readString(r.URL.Query(), "month", time.Now().Format("2006-01"))
	if !monthParamPattern.MatchString(raw) {
		app.errorResponse(w, r, http.StatusBadRequest, "month must be in YYYY-MM format")
		return time.Time{}, false
	}
	month, err := time.ParseInLocation("2006-01", raw, time.Local)
	if err != nil {
		app.errorResponse(w, r, http.StatusBadRequest, "month must be in YYYY-MM format")
		return time.Time{}, false
	}
	return month, true
}

// contentDisposition builds a Content-Disposition header value. The filename is
// assembled from a fixed prefix and a date the handler has already validated,
// but it is still stripped of quotes and line breaks so it cannot break out of
// the quoted string.
func contentDisposition(disposition, filename string) string {
	filename = strings.NewReplacer(`"`, "", "\\", "", "\r", "", "\n", "").Replace(filename)
	return fmt.Sprintf(`%s; filename="%s"`, disposition, filename)
}
