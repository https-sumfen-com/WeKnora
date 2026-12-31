package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	defaultOrgKnowledgeStatsTimezone = "Asia/Shanghai"
	defaultOrgKnowledgePeriodDays    = 14
	defaultOrgKnowledgeHeatmapDays   = 90
	orgKnowledgeSparklineDays        = 14
	maxOrgKnowledgeHeatmapDays       = 731
)

// ErrInvalidStatsQuery indicates that one or more query parameters for
// organization knowledge contribution stats are invalid.
var ErrInvalidStatsQuery = errors.New("invalid knowledge contribution stats query")

type orgKnowledgeStatsService struct {
	orgRepo      interfaces.OrganizationRepository
	shareService interfaces.KBShareService
	statsRepo    interfaces.OrgKnowledgeStatsRepository
	now          func() time.Time
}

// NewOrgKnowledgeStatsService creates the read-only service for organization
// knowledge contribution statistics.
func NewOrgKnowledgeStatsService(
	orgRepo interfaces.OrganizationRepository,
	shareService interfaces.KBShareService,
	statsRepo interfaces.OrgKnowledgeStatsRepository,
) interfaces.OrgKnowledgeStatsService {
	return &orgKnowledgeStatsService{
		orgRepo:      orgRepo,
		shareService: shareService,
		statsRepo:    statsRepo,
		now:          time.Now,
	}
}

type resolvedStatsWindow struct {
	loc          *time.Location
	timezone     string
	asOfDate     time.Time
	periodFrom   time.Time
	periodUntil  time.Time
	prevFrom     time.Time
	prevUntil    time.Time
	heatmapFrom  time.Time
	heatmapUntil time.Time
	now          time.Time
}

func resolveStatsWindow(now time.Time, req *types.OrgKnowledgeContributionStatsRequest) (*resolvedStatsWindow, error) {
	tzName := strings.TrimSpace(req.Timezone)
	if tzName == "" {
		tzName = defaultOrgKnowledgeStatsTimezone
	}
	loc, err := time.LoadLocation(tzName)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid timezone %q", ErrInvalidStatsQuery, tzName)
	}

	nowInLoc := now.In(loc)
	today := dateOnlyInLocation(nowInLoc, loc)

	asOfDate, err := parseOptionalDate(req.AsOfDate, "as_of_date", loc)
	if err != nil {
		return nil, err
	}
	if asOfDate.IsZero() {
		asOfDate = today
	}

	periodFrom, err := parseOptionalDate(req.PeriodFrom, "period_from", loc)
	if err != nil {
		return nil, err
	}
	periodUntil, err := parseOptionalDate(req.PeriodUntil, "period_until", loc)
	if err != nil {
		return nil, err
	}
	switch {
	case periodFrom.IsZero() && periodUntil.IsZero():
		periodUntil = asOfDate
		periodFrom = asOfDate.AddDate(0, 0, -(defaultOrgKnowledgePeriodDays - 1))
	case periodFrom.IsZero():
		periodFrom = periodUntil.AddDate(0, 0, -(defaultOrgKnowledgePeriodDays - 1))
	case periodUntil.IsZero():
		periodUntil = asOfDate
	}
	if periodFrom.After(periodUntil) {
		return nil, fmt.Errorf("%w: period_from must not be after period_until", ErrInvalidStatsQuery)
	}

	periodSpanDays := calendarDaysInclusive(periodFrom, periodUntil)

	prevFrom, err := parseOptionalDate(req.PrevFrom, "prev_from", loc)
	if err != nil {
		return nil, err
	}
	prevUntil, err := parseOptionalDate(req.PrevUntil, "prev_until", loc)
	if err != nil {
		return nil, err
	}
	switch {
	case prevFrom.IsZero() && prevUntil.IsZero():
		prevUntil = periodFrom.AddDate(0, 0, -1)
		prevFrom = prevUntil.AddDate(0, 0, -(periodSpanDays - 1))
	case prevFrom.IsZero() || prevUntil.IsZero():
		return nil, fmt.Errorf("%w: prev_from and prev_until must both be provided or both omitted", ErrInvalidStatsQuery)
	}
	if prevFrom.After(prevUntil) {
		return nil, fmt.Errorf("%w: prev_from must not be after prev_until", ErrInvalidStatsQuery)
	}

	heatmapFrom, err := parseOptionalDate(req.HeatmapFrom, "heatmap_from", loc)
	if err != nil {
		return nil, err
	}
	heatmapUntil, err := parseOptionalDate(req.HeatmapUntil, "heatmap_until", loc)
	if err != nil {
		return nil, err
	}
	switch {
	case heatmapFrom.IsZero() && heatmapUntil.IsZero():
		heatmapUntil = asOfDate
		heatmapFrom = asOfDate.AddDate(0, 0, -(defaultOrgKnowledgeHeatmapDays - 1))
	case heatmapFrom.IsZero():
		heatmapFrom = heatmapUntil.AddDate(0, 0, -(defaultOrgKnowledgeHeatmapDays - 1))
	case heatmapUntil.IsZero():
		heatmapUntil = asOfDate
	}
	if heatmapFrom.After(heatmapUntil) {
		return nil, fmt.Errorf("%w: heatmap_from must not be after heatmap_until", ErrInvalidStatsQuery)
	}
	if calendarDaysInclusive(heatmapFrom, heatmapUntil) > maxOrgKnowledgeHeatmapDays {
		return nil, fmt.Errorf("%w: heatmap range exceeds %d days", ErrInvalidStatsQuery, maxOrgKnowledgeHeatmapDays)
	}

	return &resolvedStatsWindow{
		loc:          loc,
		timezone:     tzName,
		asOfDate:     asOfDate,
		periodFrom:   periodFrom,
		periodUntil:  periodUntil,
		prevFrom:     prevFrom,
		prevUntil:    prevUntil,
		heatmapFrom:  heatmapFrom,
		heatmapUntil: heatmapUntil,
		now:          nowInLoc,
	}, nil
}

func dateOnlyInLocation(t time.Time, loc *time.Location) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

func parseOptionalDate(raw, field string, loc *time.Location) (time.Time, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}, nil
	}
	parsed, err := time.ParseInLocation(time.DateOnly, trimmed, loc)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %s must be YYYY-MM-DD", ErrInvalidStatsQuery, field)
	}
	return dateOnlyInLocation(parsed, loc), nil
}

func calendarDaysInclusive(from, until time.Time) int {
	// Convert both calendar dates to UTC midnight so DST transitions never
	// skew the day-count arithmetic by 1 hour.
	fromUTC := time.Date(from.Year(), from.Month(), from.Day(), 0, 0, 0, 0, time.UTC)
	untilUTC := time.Date(until.Year(), until.Month(), until.Day(), 0, 0, 0, 0, time.UTC)
	return int(untilUTC.Sub(fromUTC)/(24*time.Hour)) + 1
}

func buildDateSeries(from, until time.Time) ([]types.OrgKnowledgeDailyCount, map[string]int) {
	days := calendarDaysInclusive(from, until)
	series := make([]types.OrgKnowledgeDailyCount, days)
	index := make(map[string]int, days)
	for i := 0; i < days; i++ {
		d := from.AddDate(0, 0, i).Format(time.DateOnly)
		series[i] = types.OrgKnowledgeDailyCount{Date: d, Count: 0}
		index[d] = i
	}
	return series, index
}

func normalizeFilterSet(ids []string) map[string]struct{} {
	if len(ids) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id != "" {
			set[id] = struct{}{}
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

// GetOrganizationKnowledgeContributionStats validates the caller's membership
// in the organization, resolves visible direct-shared knowledge bases (applying
// API-key KB visibility and optional kb_ids filter), and aggregates read-only
// contribution statistics.
func (s *orgKnowledgeStatsService) GetOrganizationKnowledgeContributionStats(
	ctx context.Context,
	tenantID uint64,
	callerTenantRole types.TenantRole,
	req *types.OrgKnowledgeContributionStatsRequest,
) (*types.OrgKnowledgeContributionStatsResponse, error) {
	if req == nil || strings.TrimSpace(req.OrganizationID) == "" {
		return nil, fmt.Errorf("%w: organization_id is required", ErrInvalidStatsQuery)
	}
	orgID := strings.TrimSpace(req.OrganizationID)

	nowFn := s.now
	if nowFn == nil {
		nowFn = time.Now
	}
	window, err := resolveStatsWindow(nowFn(), req)
	if err != nil {
		return nil, err
	}

	// Reuse ListSharedKnowledgeBasesInOrganization so membership verification
	// (ErrTenantNotInOrg) and direct-shared KB resolution stay consistent with
	// GET /organizations/:id/shared-knowledge-bases while excluding non-direct
	// (agent-carried) knowledge bases.
	sharedItems, err := s.shareService.ListSharedKnowledgeBasesInOrganization(ctx, orgID, tenantID, callerTenantRole)
	if err != nil {
		return nil, err
	}

	// Guard against soft-deleted organizations that may still have stale
	// membership rows.
	if s.orgRepo != nil {
		if _, err := s.orgRepo.GetByID(ctx, orgID); err != nil {
			if errors.Is(err, repository.ErrOrganizationNotFound) {
				return nil, ErrOrgNotFound
			}
			return nil, err
		}
	}

	kbFilter := normalizeFilterSet(req.KBIDs)
	seenKB := make(map[string]struct{}, len(sharedItems))
	visibleKBIDs := make([]string, 0, len(sharedItems))
	for _, item := range sharedItems {
		if item == nil || item.KnowledgeBase == nil || item.KnowledgeBase.ID == "" {
			continue
		}
		// Exclude non-direct (agent-carried) knowledge bases.
		if item.SourceFromAgent != nil {
			continue
		}
		kbID := item.KnowledgeBase.ID
		if types.AuthorizeTenantAPIKeyKnowledgeBases(ctx, kbID) != nil {
			continue
		}
		if kbFilter != nil {
			if _, ok := kbFilter[kbID]; !ok {
				continue
			}
		}
		if _, dup := seenKB[kbID]; dup {
			continue
		}
		seenKB[kbID] = struct{}{}
		visibleKBIDs = append(visibleKBIDs, kbID)
	}

	teamDailyCounts, heatmapIndex := buildDateSeries(window.heatmapFrom, window.heatmapUntil)
	daily14From := window.asOfDate.AddDate(0, 0, -(orgKnowledgeSparklineDays - 1))
	daily14Template, daily14Index := buildDateSeries(daily14From, window.asOfDate)

	periodFromStr := window.periodFrom.Format(time.DateOnly)
	periodUntilStr := window.periodUntil.Format(time.DateOnly)
	prevFromStr := window.prevFrom.Format(time.DateOnly)
	prevUntilStr := window.prevUntil.Format(time.DateOnly)

	resp := &types.OrgKnowledgeContributionStatsResponse{
		OrganizationID:  orgID,
		KBCount:         int64(len(visibleKBIDs)),
		ByUser:          []types.OrgKnowledgeUserContribution{},
		TeamDailyCounts: teamDailyCounts,
		Timezone:        window.timezone,
		AsOfDate:        window.asOfDate.Format(time.DateOnly),
		PeriodFrom:      periodFromStr,
		PeriodUntil:     periodUntilStr,
		PrevFrom:        prevFromStr,
		PrevUntil:       prevUntilStr,
		HeatmapFrom:     window.heatmapFrom.Format(time.DateOnly),
		HeatmapUntil:    window.heatmapUntil.Format(time.DateOnly),
		UpdatedAt:       window.now.Format(time.RFC3339),
	}

	if len(visibleKBIDs) == 0 {
		return resp, nil
	}

	rows, err := s.statsRepo.ListKnowledgeAttributionByKBIDs(ctx, visibleKBIDs)
	if err != nil {
		return nil, err
	}

	type userAcc struct {
		userID          string
		email           string
		actorUserID     string
		totalDocs       int64
		periodAddedDocs int64
		dailyCounts14D  []types.OrgKnowledgeDailyCount
		lastUploadAt    time.Time
	}

	usersByID := make(map[string]*userAcc)
	for _, row := range rows {
		resp.TotalDocs++

		var localDate string
		inPeriod := false
		inPrev := false
		if !row.CreatedAt.IsZero() {
			localTime := row.CreatedAt.In(window.loc)
			localDate = localTime.Format(time.DateOnly)
			inPeriod = localDate >= periodFromStr && localDate <= periodUntilStr
			inPrev = localDate >= prevFromStr && localDate <= prevUntilStr
			if inPeriod {
				resp.PeriodAddedDocs++
			}
			if inPrev {
				resp.PrevAddedDocs++
			}
			if idx, ok := heatmapIndex[localDate]; ok {
				resp.TeamDailyCounts[idx].Count++
			}
		}

		matchedUserID := strings.TrimSpace(row.MatchedUserID)
		actorUserID := strings.TrimSpace(row.ActorUserID)
		if matchedUserID == "" || actorUserID == "" {
			resp.UnattributedCount++
			if inPeriod {
				resp.UnattributedPeriodAddedDocs++
			}
			continue
		}

		acc, exists := usersByID[matchedUserID]
		if !exists {
			counts := make([]types.OrgKnowledgeDailyCount, len(daily14Template))
			copy(counts, daily14Template)
			acc = &userAcc{
				userID:         matchedUserID,
				email:          row.UserEmail,
				actorUserID:    actorUserID,
				dailyCounts14D: counts,
			}
			usersByID[matchedUserID] = acc
		}
		acc.totalDocs++
		if inPeriod {
			acc.periodAddedDocs++
		}
		if localDate != "" {
			if idx, ok := daily14Index[localDate]; ok {
				acc.dailyCounts14D[idx].Count++
			}
		}
		if !row.CreatedAt.IsZero() && row.CreatedAt.After(acc.lastUploadAt) {
			acc.lastUploadAt = row.CreatedAt
		}
	}

	if len(usersByID) == 0 {
		return resp, nil
	}

	ordered := make([]*userAcc, 0, len(usersByID))
	for _, acc := range usersByID {
		ordered = append(ordered, acc)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].periodAddedDocs != ordered[j].periodAddedDocs {
			return ordered[i].periodAddedDocs > ordered[j].periodAddedDocs
		}
		if ordered[i].totalDocs != ordered[j].totalDocs {
			return ordered[i].totalDocs > ordered[j].totalDocs
		}
		if !ordered[i].lastUploadAt.Equal(ordered[j].lastUploadAt) {
			return ordered[i].lastUploadAt.After(ordered[j].lastUploadAt)
		}
		return ordered[i].actorUserID < ordered[j].actorUserID
	})

	resp.ByUser = make([]types.OrgKnowledgeUserContribution, 0, len(ordered))
	for _, acc := range ordered {
		lastUploadAt := ""
		if !acc.lastUploadAt.IsZero() {
			lastUploadAt = acc.lastUploadAt.In(window.loc).Format(time.RFC3339)
		}
		resp.ByUser = append(resp.ByUser, types.OrgKnowledgeUserContribution{
			UserID:          acc.userID,
			Email:           acc.email,
			ActorUserID:     acc.actorUserID,
			TotalDocs:       acc.totalDocs,
			PeriodAddedDocs: acc.periodAddedDocs,
			DailyCounts14D:  acc.dailyCounts14D,
			LastUploadAt:    lastUploadAt,
		})
	}

	return resp, nil
}
