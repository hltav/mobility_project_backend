package api

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"go.laravel.com/config"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/models"
	"app/services"
)

const studioCode = `^[A-Za-z0-9][A-Za-z0-9.-]{0,31}$`
const studioDate = `^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-][0-9]{2}:[0-9]{2})$`

type studioSegment struct {
	LineID        *int64 `json:"operational_line_id"`
	SourceStart   *int64 `json:"source_start_sequence"`
	SourceEnd     *int64 `json:"source_end_sequence"`
	GeometryStart *int64 `json:"geometry_start_anchor,omitempty"`
	GeometryEnd   *int64 `json:"geometry_end_anchor,omitempty"`
}

func (s *studioSegment) Rules() validation.Rules {
	return validation.For(s, rule.Field(&s.LineID, rule.Required, rule.Min(1)),
		rule.Field(&s.SourceStart, rule.Required, rule.Min(0)), rule.Field(&s.SourceEnd, rule.Required, rule.Min(1)),
		rule.Field(&s.GeometryStart, rule.Filled, rule.Min(0)), rule.Field(&s.GeometryEnd, rule.Filled, rule.Min(0)))
}

type studioPlan struct {
	Code      string          `json:"code"`
	FeedID    *int64          `json:"source_feed_version_id"`
	PatternID *int64          `json:"parent_pattern_id"`
	Evidence  *string         `json:"evidence_reference,omitempty"`
	Segments  []studioSegment `json:"segments"`
}

func (f *studioPlan) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Code, rule.Required, rule.Regex(studioCode)),
		rule.Field(&f.FeedID, rule.Required, rule.Min(1)), rule.Field(&f.PatternID, rule.Required, rule.Min(1)),
		rule.Field(&f.Evidence, rule.Max(500)), rule.Field(&f.Segments, rule.Required, rule.Between(2, 8)))
}

type studioStoreForm struct {
	Plan     *studioPlan `json:"plan"`
	PlanHash string      `json:"plan_hash"`
}

func (f *studioStoreForm) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Plan, rule.Required), rule.Field(&f.PlanHash, rule.Required, rule.Regex(`^[a-f0-9]{64}$`)))
}

type MappingIdentity struct {
	LineID    *int64                     `json:"operational_line_id"`
	FeedID    *int64                     `json:"feed_version_id"`
	RouteID   *int64                     `json:"route_id"`
	PatternID *int64                     `json:"pattern_id"`
	Direction validation.Sometimes[*int] `json:"gtfs_direction_id,omitzero"`
}

func (f *MappingIdentity) rules() []validation.FieldRules {
	return []validation.FieldRules{
		rule.Field(&f.LineID, rule.Required, rule.Min(1)), rule.Field(&f.FeedID, rule.Required, rule.Min(1)),
		rule.Field(&f.RouteID, rule.Required, rule.Min(1)), rule.Field(&f.PatternID, rule.Required, rule.Min(1)),
		rule.Field(&f.Direction, rule.In(0, 1)),
	}
}

type studioMappingForm struct {
	MappingIdentity
	Confirm *bool                        `json:"confirm"`
	Reason  string                       `json:"reason"`
	Replace validation.Sometimes[*int64] `json:"replace_mapping_id,omitzero"`
}

func (f *studioMappingForm) Rules() validation.Rules {
	return validation.For(f, append(f.MappingIdentity.rules(), rule.Field(&f.Confirm, rule.Required),
		rule.Field(&f.Reason, rule.Required, rule.Max(500)), rule.Field(&f.Replace, rule.Min(1)))...)
}

type StudioDecision struct {
	ExpectedRevision *int64  `json:"expected_revision"`
	Reason           string  `json:"reason"`
	Evidence         string  `json:"evidence_reference"`
	Actor            *string `json:"actor,omitempty"`
	ActorReference   *string `json:"actor_reference,omitempty"`
}

func (f *StudioDecision) Rules() validation.Rules {
	return validation.For(f, f.rules()...)
}

func (f *StudioDecision) rules() []validation.FieldRules {
	return []validation.FieldRules{
		rule.Field(&f.ExpectedRevision, rule.Required, rule.Between(0, int64(9223372036854775806))),
		rule.Field(&f.Reason, rule.Required, rule.Max(500)), rule.Field(&f.Evidence, rule.Required, rule.Max(2000)),
		rule.Field(&f.Actor, rule.Missing), rule.Field(&f.ActorReference, rule.Missing),
	}
}

type studioApprovalForm struct {
	StudioDecision
	MappingIdentity
	ValidUntil validation.Sometimes[*string] `json:"valid_until,omitzero"`
}

func (f *studioApprovalForm) Rules() validation.Rules {
	return validation.For(f, append(append(f.StudioDecision.rules(), f.MappingIdentity.rules()...),
		rule.Field(&f.ValidUntil, rule.Regex(studioDate), rule.Func(func(_ context.Context, field validation.Field) error {
			if _, err := time.Parse(time.RFC3339Nano, field.String()); err != nil {
				return &validation.Failure{Rule: "date"}
			}
			return nil
		})))...)
}

func StudioRoute(r *web.Request) *web.Response {
	return studioRead(r, "/routes/"+url.PathEscape(r.PathValue("code")))
}

func StudioIndex(r *web.Request) *web.Response { return studioRead(r, "/normalizations") }

func StudioShow(r *web.Request) *web.Response {
	return studioRead(r, "/normalizations/"+r.PathValue("id"))
}

func StudioShowApproval(r *web.Request) *web.Response {
	return studioRead(r, "/operational-mapping-approvals/"+r.PathValue("id"))
}

func StudioPreview(r *web.Request) *web.Response {
	return studioWrite[studioPlan](r, "/normalizations/preview", false)
}

func StudioStore(r *web.Request) *web.Response {
	return studioWrite[studioStoreForm](r, "/normalizations", true)
}

func StudioStoreMapping(r *web.Request) *web.Response {
	return studioWrite[studioMappingForm](r, "/line-route-mappings", true)
}

func StudioApprove(r *web.Request) *web.Response {
	return studioWrite[studioApprovalForm](r, "/operational-mapping-approvals", true)
}

func StudioRevoke(r *web.Request) *web.Response {
	return studioWrite[StudioDecision](r, "/operational-mapping-approvals/"+r.PathValue("id")+"/revoke", true)
}

func studioAccess(r *web.Request) (string, *web.Response) {
	svc := services.From(r)
	env := config.From(r).App.Env
	if !svc.GTFSStudioEnabled || (env != "local" && env != "testing") {
		return "", web.Abort(http.StatusNotFound)
	}
	user := models.CurrentUser(r)
	if user == nil {
		return "", message(http.StatusUnauthorized, "Unauthenticated.")
	}
	actor := strconv.FormatInt(user.ID, 10)
	if !slices.Contains(svc.GTFSStudioAdminIDs, actor) {
		return "", web.Abort(http.StatusForbidden)
	}
	return actor, nil
}

func studioRead(r *web.Request, path string) *web.Response {
	if _, denied := studioAccess(r); denied != nil {
		return denied
	}
	return studioForward(r, http.MethodGet, path, nil)
}

func studioWrite[T any](r *web.Request, path string, withActor bool) *web.Response {
	actor, denied := studioAccess(r)
	if denied != nil {
		return denied
	}
	form, err := r.Validate[T]()
	if err != nil {
		return web.Fail(err)
	}
	raw, err := jsonv2.Marshal(form)
	if err != nil {
		return web.Fail(err)
	}
	if withActor {
		var body map[string]json.RawMessage
		if err := json.Unmarshal(raw, &body); err != nil {
			return web.Fail(err)
		}
		body["actor"], _ = json.Marshal(actor)
		raw, err = json.Marshal(body)
		if err != nil {
			return web.Fail(err)
		}
	}
	return studioForward(r, http.MethodPost, path, raw)
}

func studioForward(r *web.Request, method, path string, body json.RawMessage) *web.Response {
	svc := services.From(r)
	if len(svc.ProcessorAdminToken) < 32 {
		return web.Abort(http.StatusServiceUnavailable)
	}
	response, err := svc.GTFSStudioRequest(r, method, path, svc.ProcessorAdminToken, body)
	fallback := map[string]string{"error": "gtfs_studio_unavailable"}
	if err != nil {
		return noStore(web.JSON(fallback).WithStatus(http.StatusServiceUnavailable))
	}
	var payload any = json.RawMessage(response.Body)
	if !json.Valid(response.Body) || string(response.Body) == "null" {
		payload = fallback
	}
	return noStore(web.JSON(payload).WithStatus(response.Status))
}

func StudioLineCatalog(r *web.Request) *web.Response {
	if _, denied := studioAccess(r); denied != nil {
		return denied
	}
	catalog, err := services.From(r).LineCatalog(r)
	if err != nil {
		return web.Fail(err)
	}
	return noStore(data(catalog))
}
