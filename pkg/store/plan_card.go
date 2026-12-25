package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/3130585774/netflow/pkg/proto"
)

func (s *Store) ListRegions(ctx context.Context) ([]proto.RegionInfo, error) {
	rows, err := s.QueryContext(ctx, `select region_id, name from regions order by region_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.RegionInfo{}
	for rows.Next() {
		var r proto.RegionInfo
		if err := rows.Scan(&r.RegionID, &r.Name); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) UpsertRegion(ctx context.Context, id, name string) (proto.RegionInfo, error) {
	if id == "" {
		return proto.RegionInfo{}, errors.New("region_id is required")
	}
	if name == "" {
		name = id
	}
	_, err := s.ExecContext(ctx, `insert into regions(region_id, name, created_at) values(?,?,?)
		on conflict(region_id) do update set name=excluded.name`, id, name, time.Now().UTC())
	return proto.RegionInfo{RegionID: id, Name: name}, err
}

func (s *Store) ListPlans(ctx context.Context) ([]proto.PlanInfo, error) {
	rows, err := s.QueryContext(ctx, `select plan_id, name, days, tunnel_limit, monthly_traffic_max, default_rate_limit, price_cents, currency from plans order by created_at desc`)
	if err != nil {
		return nil, err
	}
	out := []proto.PlanInfo{}
	for rows.Next() {
		var p proto.PlanInfo
		if err := rows.Scan(&p.PlanID, &p.Name, &p.Days, &p.TunnelLimit, &p.MonthlyTrafficMax, &p.DefaultRateLimit, &p.PriceCents, &p.Currency); err != nil {
			rows.Close()
			return nil, err
		}
		if p.Currency == "" {
			p.Currency = "CNY"
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	// Batch-load all plan_regions in one query instead of N+1 per plan.
	regRows, err := s.QueryContext(ctx, `select plan_id, region_id from plan_regions order by region_id`)
	if err != nil {
		return nil, err
	}
	defer regRows.Close()
	regMap := map[string][]string{}
	for regRows.Next() {
		var pid, rid string
		if err := regRows.Scan(&pid, &rid); err != nil {
			return nil, err
		}
		regMap[pid] = append(regMap[pid], rid)
	}
	if err := regRows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if list := regMap[out[i].PlanID]; list != nil {
			out[i].Regions = list
		} else {
			out[i].Regions = []string{}
		}
	}
	return out, nil
}

func (s *Store) UpsertPlan(ctx context.Context, p proto.PlanInfo) (proto.PlanInfo, error) {
	if p.PlanID == "" {
		p.PlanID = newID("plan")
	}
	if p.Name == "" {
		return proto.PlanInfo{}, errors.New("plan name is required")
	}
	if p.Days <= 0 {
		p.Days = 30
	}
	if p.Currency == "" {
		p.Currency = "CNY"
	}
	if p.PriceCents < 0 {
		return proto.PlanInfo{}, errors.New("price_cents must be >= 0")
	}
	if len(p.Regions) == 0 {
		p.Regions = []string{"default"}
	}
	now := time.Now().UTC()
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return proto.PlanInfo{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `insert into plans(plan_id, name, days, tunnel_limit, monthly_traffic_max, default_rate_limit, price_cents, currency, created_at) values(?,?,?,?,?,?,?,?,?)
		on conflict(plan_id) do update set name=excluded.name, days=excluded.days, tunnel_limit=excluded.tunnel_limit, monthly_traffic_max=excluded.monthly_traffic_max, default_rate_limit=excluded.default_rate_limit, price_cents=excluded.price_cents, currency=excluded.currency`,
		p.PlanID, p.Name, p.Days, p.TunnelLimit, p.MonthlyTrafficMax, p.DefaultRateLimit, p.PriceCents, p.Currency, now); err != nil {
		return proto.PlanInfo{}, err
	}
	if _, err := tx.ExecContext(ctx, `delete from plan_regions where plan_id = ?`, p.PlanID); err != nil {
		return proto.PlanInfo{}, err
	}
	for _, region := range p.Regions {
		if _, err := tx.ExecContext(ctx, insertIgnore(`insert into regions(region_id, name, created_at) values(?,?,?)`, "(region_id)"), region, region, now); err != nil {
			return proto.PlanInfo{}, err
		}
		if _, err := tx.ExecContext(ctx, `insert into plan_regions(plan_id, region_id) values(?,?)`, p.PlanID, region); err != nil {
			return proto.PlanInfo{}, err
		}
	}
	return p, tx.Commit()
}

func (s *Store) GenerateCards(ctx context.Context, planID string, count int) ([]proto.RedeemCardInfo, error) {
	if count <= 0 || count > 1000 {
		return nil, errors.New("count must be between 1 and 1000")
	}
	var exists int
	if err := s.QueryRowContext(ctx, `select count(*) from plans where plan_id = ?`, planID).Scan(&exists); err != nil {
		return nil, err
	}
	if exists == 0 {
		return nil, errors.New("plan not found")
	}
	out := make([]proto.RedeemCardInfo, 0, count)
	for i := 0; i < count; i++ {
		c := proto.RedeemCardInfo{Code: strings.ToUpper(newToken()[:20]), PlanID: planID, Status: "unused", CreatedAt: time.Now().UTC()}
		if _, err := s.ExecContext(ctx, `insert into redeem_cards(code, plan_id, status, created_at) values(?,?,?,?)`, c.Code, c.PlanID, c.Status, c.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func (s *Store) ListCards(ctx context.Context) ([]proto.RedeemCardInfo, error) {
	rows, err := s.QueryContext(ctx, `select code, plan_id, status, redeemed_by, redeemed_at, expires_at, created_at from redeem_cards order by created_at desc`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proto.RedeemCardInfo{}
	for rows.Next() {
		var c proto.RedeemCardInfo
		var redeemedAt, expiresAt sql.NullTime
		var createdAt time.Time
		if err := rows.Scan(&c.Code, &c.PlanID, &c.Status, &c.RedeemedBy, &redeemedAt, &expiresAt, &createdAt); err != nil {
			return nil, err
		}
		c.RedeemedAt = fromNullTime(redeemedAt)
		c.ExpiresAt = fromNullTime(expiresAt)
		c.CreatedAt = createdAt.UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) RedeemCard(ctx context.Context, user proto.UserInfo, code string) (proto.EntitlementInfo, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return proto.EntitlementInfo{}, err
	}
	defer tx.Rollback()
	var plan proto.PlanInfo
	err = tx.QueryRowContext(ctx, `select p.plan_id, p.name, p.days, p.tunnel_limit, p.monthly_traffic_max, p.default_rate_limit
		from redeem_cards c join plans p on p.plan_id = c.plan_id where c.code = ? and c.status = 'unused' for update of c`, code).
		Scan(&plan.PlanID, &plan.Name, &plan.Days, &plan.TunnelLimit, &plan.MonthlyTrafficMax, &plan.DefaultRateLimit)
	if errors.Is(err, sql.ErrNoRows) {
		return proto.EntitlementInfo{}, errors.New("card not found or already redeemed")
	}
	if err != nil {
		return proto.EntitlementInfo{}, err
	}
	e, err := grantPlanEntitlementTx(ctx, tx, user.UserID, plan)
	if err != nil {
		return proto.EntitlementInfo{}, err
	}
	e.TenantID = normalizeTenant(user.TenantID)
	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `update redeem_cards set status = 'redeemed', redeemed_by = ?, redeemed_at = ?, expires_at = ? where code = ?`,
		user.UserID, now, e.ExpiresAt, code); err != nil {
		return proto.EntitlementInfo{}, err
	}
	_, _ = tx.ExecContext(ctx, `insert into billing_records(record_id, tenant_id, user_id, kind, amount, note, created_at) values(?,?,?,?,?,?,?)`,
		newID("bill"), e.TenantID, user.UserID, "card_redeemed", 0, fmt.Sprintf("card=%s plan=%s", code, plan.PlanID), now)
	return e, tx.Commit()
}

func grantPlanEntitlementTx(ctx context.Context, tx *Tx, userID string, plan proto.PlanInfo) (proto.EntitlementInfo, error) {
	regionRows, err := tx.QueryContext(ctx, `select region_id from plan_regions where plan_id = ? order by region_id`, plan.PlanID)
	if err != nil {
		return proto.EntitlementInfo{}, err
	}
	var regions []string
	for regionRows.Next() {
		var region string
		if err := regionRows.Scan(&region); err != nil {
			regionRows.Close()
			return proto.EntitlementInfo{}, err
		}
		regions = append(regions, region)
	}
	if err := regionRows.Close(); err != nil {
		return proto.EntitlementInfo{}, err
	}
	start := time.Now().UTC()
	var currentExpires time.Time
	err = tx.QueryRowContext(ctx, `select expires_at from user_entitlements where user_id = ?`, userID).Scan(&currentExpires)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return proto.EntitlementInfo{}, err
	}
	if err == nil && currentExpires.UTC().After(start) {
		start = currentExpires.UTC()
	}
	expiresAt := start.AddDate(0, 0, plan.Days)
	now := time.Now().UTC()
	e := proto.EntitlementInfo{UserID: userID, PlanID: plan.PlanID, TunnelLimit: plan.TunnelLimit, MonthlyTrafficMax: plan.MonthlyTrafficMax, DefaultRateLimit: plan.DefaultRateLimit, Regions: regions, ExpiresAt: expiresAt}
	if _, err := tx.ExecContext(ctx, `insert into user_entitlements(user_id, plan_id, tunnel_limit, monthly_traffic_max, default_rate_limit, expires_at, updated_at) values(?,?,?,?,?,?,?)
		on conflict(user_id) do update set plan_id=excluded.plan_id, tunnel_limit=excluded.tunnel_limit, monthly_traffic_max=excluded.monthly_traffic_max, default_rate_limit=excluded.default_rate_limit, expires_at=excluded.expires_at, updated_at=excluded.updated_at`,
		e.UserID, e.PlanID, e.TunnelLimit, e.MonthlyTrafficMax, e.DefaultRateLimit, e.ExpiresAt, now); err != nil {
		return proto.EntitlementInfo{}, err
	}
	if _, err := tx.ExecContext(ctx, `update users set plan_id = ?, tunnel_limit = ?, monthly_traffic_max = ?, default_rate_limit = ?, expires_at = ? where user_id = ?`,
		e.PlanID, e.TunnelLimit, e.MonthlyTrafficMax, e.DefaultRateLimit, e.ExpiresAt, e.UserID); err != nil {
		return proto.EntitlementInfo{}, err
	}
	return e, nil
}
