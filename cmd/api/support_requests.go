package main

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/HalefS/lira/internal/data"
	"github.com/HalefS/lira/internal/validator"
)

// datePattern matches the "YYYY-MM-DD" the range filters accept. Checked here
// rather than left to the database, where a malformed value would come back as
// an internal error instead of a message saying which filter was wrong.
var datePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// validateSupportRequests checks the third-party handovers sent with an issue
// create/update request and returns them normalized, ready to store.
//
// It runs in two steps, mirroring validateConsumableUses:
//  1. shape — company, status, the fields its Settings configuration requires,
//     and the two timestamps (data.ValidateSupportRequests);
//  2. normalization a browser form can't be trusted to have done: whitespace
//     trimmed and the two timestamps parsed into real times with the turnaround
//     derived from them.
//
// The old company-specific columns are no longer written: every value lives in
// the handover's Fields bag, keyed by the definition it was entered for. Fields
// a manager later removed are still accepted so an old row can be re-saved
// without losing the values the history shows.
//
// Problems are added to v; the returned error is only for unexpected (database)
// failures.
func (app *application) validateSupportRequests(v *validator.Validator, uses []data.SupportRequestUse) ([]data.SupportRequestRecord, error) {
	out := make([]data.SupportRequestRecord, 0, len(uses))
	if len(uses) == 0 {
		return out, nil
	}

	// The catalog is the authority on which companies exist and which fields
	// each one carries. Loaded once per request rather than per handover.
	companies, err := app.models.SupportCompanies.GetAll()
	if err != nil {
		return nil, err
	}

	shape := validator.New()
	data.ValidateSupportRequests(shape, uses, companies)
	if !shape.Valid() {
		for key, msg := range shape.Errors {
			v.AddError(key, msg)
		}
		return nil, nil
	}

	bySlug := make(map[string]*data.SupportCompany, len(companies))
	for _, c := range companies {
		bySlug[c.Slug] = c
	}

	for _, u := range uses {
		if u.Status == "" {
			u.Status = data.SupportStatusPending
		}
		u.Notes = strings.TrimSpace(u.Notes)

		rec, ok := data.BuildSupportRequestRecord(u, bySlug[u.Company])
		if !ok {
			// The shape check above already rejected anything malformed, so
			// reaching here means the value is empty, not broken.
			v.AddError("support_requests", "contains an unreadable date and time")
			return nil, nil
		}
		// A solution dated before the report would be rejected by the database
		// as a 500, so it is caught here where it can be explained.
		if rec.StartedAt != nil && rec.ResolvedAt != nil && rec.ResolvedAt.Before(*rec.StartedAt) {
			v.AddError("support_requests", "the solution time cannot be before the reported time")
			return nil, nil
		}
		out = append(out, rec)
	}

	return out, nil
}

// setIssueSupportRequests stores an issue's third-party handovers, writing the
// error response itself and reporting whether it did — the two failures it can
// produce (a repeated Telefónica ticket, or a handover that vanished while the
// form was open) are both things the user can fix by reopening the issue, so
// they come back as validation errors rather than a 500.
func (app *application) setIssueSupportRequests(w http.ResponseWriter, r *http.Request, issueID int64, uses []data.SupportRequestRecord, loggedBy int64) error {
	err := app.models.SupportRequests.SetForIssue(issueID, uses, loggedBy)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, data.ErrDuplicateSupportTicket):
		v := validator.New()
		v.AddError("support_requests", "the same third-party reference is already logged on this issue")
		app.failedValidationResponse(w, r, v.Errors)
	case errors.Is(err, data.ErrRecordNotFound):
		v := validator.New()
		v.AddError("support_requests", "one of the third-party handovers no longer exists on this issue — reopen the issue and try again")
		app.failedValidationResponse(w, r, v.Errors)
	default:
		app.serverErrorResponse(w, r, err)
	}
	return err
}

// resolveIssueHandovers closes an issue's still-open third-party handovers when
// the issue itself is saved as Ok, dating them at the issue's own resolution
// moment. The issue form is not expected to do this: the rule has to hold for a
// status changed from the API, the offline outbox or any future client too, and
// the issue has already been saved by the time this runs.
//
// An issue saved as Ok without an end time has no resolution moment to copy, so
// the handover is closed at the time of the save instead of being left pending.
// The bool reports whether the caller may continue; a database failure has
// already been written to w.
func (app *application) resolveIssueHandovers(w http.ResponseWriter, r *http.Request, issue *data.Issue) bool {
	resolvedAt, ok := handoverResolutionMoment(issue, time.Now())
	if !ok {
		return true
	}

	if err := app.models.SupportRequests.MarkSolvedForIssue(issue.ID, resolvedAt); err != nil {
		app.serverErrorResponse(w, r, err)
		return false
	}
	return true
}

// handoverResolutionMoment reports the moment an issue's open handovers should
// be closed at, and whether there is anything to close. A Pending issue leaves
// its handovers alone; an Ok issue dates them at its own resolution, falling
// back to the save itself when the issue was never given an end time.
func handoverResolutionMoment(issue *data.Issue, now time.Time) (time.Time, bool) {
	if issue.Status != "Ok" {
		return time.Time{}, false
	}
	if issue.ResolvedAt != nil {
		return *issue.ResolvedAt, true
	}
	return now, true
}

// listSupportRequestsHandler powers the third-party support page: every
// handover in an optional date range, plus the per-company turnaround summary
// for that same range.
//
// The range is filtered on created_at — when the handover was logged — which is
// the same anchor every other date filter in the app uses. An absent from or to
// is unbounded, so the page can open on "everything" and narrow from there.
//
// Read-only for every authenticated user, like /v1/consumables: handovers are
// edited through the issue they belong to, which keeps the owner-or-manager
// check in one place.
func (app *application) listSupportRequestsHandler(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	from := app.readString(qs, "from", "")
	to := app.readString(qs, "to", "")
	status, statusOK := data.NormalizeSupportStatusFilter(app.readString(qs, "status", ""))

	v := validator.New()
	for field, value := range map[string]string{"from": from, "to": to} {
		if value != "" {
			v.Check(datePattern.MatchString(value), field, "must be a date in YYYY-MM-DD format")
		}
	}
	if from != "" && to != "" {
		v.Check(from <= to, "from", "must be on or before the end date")
	}
	if !statusOK {
		v.AddError("status", "must be one of pending or solved")
	}
	if !v.Valid() {
		app.failedValidationResponse(w, r, v.Errors)
		return
	}

	stats, err := app.models.SupportRequests.GetStats(from, to, status)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}
	// Stats are computed over every matching row, so they are unaffected by the
	// limit: the page's headline numbers describe the whole range even while the
	// table below shows only the first page of it.
	limit, capped := app.readLimit(r)

	requests, total, err := app.models.SupportRequests.GetList(from, to, status, limit)
	if err != nil {
		app.serverErrorResponse(w, r, err)
		return
	}

	app.writeJSON(w, http.StatusOK, envelope{
		"requests":     requests,
		"stats":        stats,
		"total":        total,
		"limit":        limit,
		"limit_capped": capped,
	}, nil)
}
