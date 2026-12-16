package store

import (
	"context"
	"encoding/json"
)

func (s *Store) UpdateAccount(ctx context.Context, a Account) (bool, error) {
	tag, err := s.Conn(ctx).Exec(ctx, `UPDATE accounts SET name=$2,engine=$3,auth_method=$4,config=$5,enabled=$6,max_concurrency=$7,group_name=NULLIF($8,'') WHERE id=$1`, a.ID, a.Name, a.Engine, a.AuthMethod, a.Config, a.Enabled, a.MaxConcurrency, value(a.GroupName))
	return tag.RowsAffected() > 0, err
}
func (s *Store) DeleteAccount(ctx context.Context, id string) (bool, error) {
	tag, err := s.Conn(ctx).Exec(ctx, `DELETE FROM accounts WHERE id=$1`, id)
	return tag.RowsAffected() > 0, err
}
func (s *Store) UpdateApplication(ctx context.Context, a Application) (bool, error) {
	basis := a.BudgetBasis
	if basis == "" {
		basis = "reported_only"
	}
	wsMode := a.WorkspaceAccessMode
	if wsMode == "" {
		wsMode = "none"
	}
	tag, err := s.Conn(ctx).Exec(ctx, `UPDATE applications SET name=$2,group_name=NULLIF($3,''),disabled=$4,allow_workspaces=$5,allow_workspace_writes=$6,max_inflight=$7,priority=$8,budget_usd=$9,budget_alert_pct=$10,budget_basis=$11,workspace_access_mode=$12,workspace_runner_uid=$13,workspace_runner_gid=$14 WHERE id=$1`, a.ID, a.Name, value(a.GroupName), a.Disabled, a.AllowWorkspaces, a.AllowWorkspaceWrites, a.MaxInflight, a.Priority, a.BudgetUSD, a.BudgetAlertPct, basis, wsMode, a.WorkspaceRunnerUID, a.WorkspaceRunnerGID)
	return tag.RowsAffected() > 0, err
}
func (s *Store) DeleteApplication(ctx context.Context, id string) (bool, error) {
	tag, err := s.Conn(ctx).Exec(ctx, `DELETE FROM applications WHERE id=$1`, id)
	return tag.RowsAffected() > 0, err
}
func (s *Store) DeleteProfile(ctx context.Context, id string) (bool, error) {
	tag, err := s.Conn(ctx).Exec(ctx, `DELETE FROM profiles WHERE id=$1`, id)
	return tag.RowsAffected() > 0, err
}

func (s *Store) ListProfiles(ctx context.Context) ([]Profile, error) {
	rows, err := s.DB.Query(ctx, `SELECT p.id,p.name,p.kind,p.capability,p.required_capabilities,p.defaults,p.timeout_s,p.policy,p.routing_mode,p.embedding_space,p.embedding_dimensions,COALESCE((SELECT jsonb_agg(jsonb_build_object('embedding_space',t.embedding_space,'engine',t.engine,'model',t.model,'account_id',t.account_id,'effort',t.effort,'speed',t.speed,'allow_custom_model',t.allow_custom_model) ORDER BY t.position) FROM profile_targets t WHERE t.profile_id=p.id),'[]'::jsonb) FROM profiles p ORDER BY p.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Profile{}
	for rows.Next() {
		var p Profile
		var reqCaps, targets []byte
		if err := rows.Scan(&p.ID, &p.Name, &p.Kind, &p.Capability, &reqCaps, &p.Defaults, &p.TimeoutS, &p.Policy, &p.RoutingMode, &p.EmbeddingSpace, &p.EmbeddingDimensions, &targets); err != nil {
			return nil, err
		}
		if len(reqCaps) > 0 {
			_ = json.Unmarshal(reqCaps, &p.RequiredCapabilities)
		}
		if err := json.Unmarshal(targets, &p.Targets); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
