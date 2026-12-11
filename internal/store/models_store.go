package store

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/varaprasadreddy9676/ai-gateway/internal/engines"
)

func (s *Store) AccountModels(ctx context.Context, id string) ([]AccountModel, error) {
	var engine string
	_ = s.DB.QueryRow(ctx, `SELECT engine FROM accounts WHERE id=$1`, id).Scan(&engine)
	rows, err := s.DB.Query(ctx, `SELECT account_id,model,label,description,efforts,default_effort,speeds,visible,context_window,max_output,tools,vision,structured_output,refreshed_at FROM account_models WHERE account_id=$1 ORDER BY label,model`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AccountModel{}
	for rows.Next() {
		var m AccountModel
		var efforts, speeds []byte
		if err := rows.Scan(&m.AccountID, &m.Model, &m.Label, &m.Description, &efforts, &m.DefaultEffort, &speeds, &m.Visible, &m.ContextWindow, &m.MaxOutput, &m.Tools, &m.Vision, &m.StructuredOutput, &m.RefreshedAt); err != nil {
			return nil, err
		}
		m.Efforts, m.Speeds = efforts, speeds
		m.Capabilities = engines.EffectiveCapabilities(engine, &engines.ModelCapabilityOverride{
			MaxContextTokens: m.ContextWindow,
			MaxOutputTokens:  m.MaxOutput,
			Tools:            m.Tools,
			Vision:           m.Vision,
			StructuredOutput: m.StructuredOutput,
			HasSpeed:         strings.Contains(string(speeds), `"priority"`) || strings.Contains(string(speeds), `"fast"`),
			HasEffort:        len(efforts) > 2,
		})
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) SaveAccountModels(ctx context.Context, id string, models []AccountModel) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `DELETE FROM account_models WHERE account_id=$1`, id); err != nil {
		return err
	}
	for _, m := range models {
		efforts := m.Efforts
		if len(efforts) == 0 {
			efforts = []byte("[]")
		}
		speeds := m.Speeds
		if len(speeds) == 0 {
			speeds = []byte("[]")
		}
		_, err = tx.Exec(ctx, `INSERT INTO account_models(account_id,model,label,description,efforts,default_effort,speeds,visible,context_window,max_output,tools,vision,structured_output,refreshed_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,now())`, id, m.Model, m.Label, m.Description, efforts, m.DefaultEffort, speeds, m.Visible, m.ContextWindow, m.MaxOutput, m.Tools, m.Vision, m.StructuredOutput)
		if err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO account_model_refresh(account_id,refreshed_at,last_error) VALUES($1,now(),'') ON CONFLICT(account_id) DO UPDATE SET refreshed_at=now(),last_error=''`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) ModelsUnion(ctx context.Context, engine string) ([]CatalogModel, error) {
	rows, err := s.DB.Query(ctx, `SELECT am.model,am.label,am.description,am.efforts,am.default_effort,am.speeds,am.context_window,am.max_output,am.tools,am.vision,am.structured_output,a.id,a.name FROM account_models am JOIN accounts a ON a.id=am.account_id AND a.enabled AND a.engine=$1 WHERE am.visible ORDER BY am.label,a.name`, engine)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byModel := map[string]*CatalogModel{}
	order := []string{}
	for rows.Next() {
		var model, label, description, effort, accountID, account string
		var efforts, speeds []byte
		var ctxWin, maxOut *int
		var tools, vision, structOut *bool
		if err := rows.Scan(&model, &label, &description, &efforts, &effort, &speeds, &ctxWin, &maxOut, &tools, &vision, &structOut, &accountID, &account); err != nil {
			return nil, err
		}
		caps := engines.EffectiveCapabilities(engine, &engines.ModelCapabilityOverride{
			MaxContextTokens: ctxWin,
			MaxOutputTokens:  maxOut,
			Tools:            tools,
			Vision:           vision,
			StructuredOutput: structOut,
			HasSpeed:         strings.Contains(string(speeds), `"priority"`) || strings.Contains(string(speeds), `"fast"`),
			HasEffort:        len(efforts) > 2,
		})
		item := byModel[model]
		if item == nil {
			item = &CatalogModel{Model: model, Label: label, Description: description, Efforts: []string{}, DefaultEffort: effort, Speeds: speeds, Capabilities: caps, Accounts: []ModelAvailability{}}
			_ = json.Unmarshal(efforts, &item.Efforts)
			byModel[model] = item
			order = append(order, model)
		} else {
			var availableEfforts []string
			_ = json.Unmarshal(efforts, &availableEfforts)
			for _, value := range availableEfforts {
				if !contains(item.Efforts, value) {
					item.Efforts = append(item.Efforts, value)
				}
			}
			item.Speeds = mergeSpeedTiers(item.Speeds, speeds)
			item.Capabilities = engines.MergeCapabilities([]engines.EngineCapabilities{item.Capabilities, caps})
		}
		item.Accounts = append(item.Accounts, ModelAvailability{AccountID: accountID, Account: account})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]CatalogModel, 0, len(order))
	for _, key := range order {
		out = append(out, *byModel[key])
	}
	return out, nil
}

// EffectiveTargetCapabilities returns merged engine + account_models capability flags for a target.
func (s *Store) EffectiveTargetCapabilities(ctx context.Context, engine, model string) engines.EngineCapabilities {
	rows, err := s.DB.Query(ctx, `
		SELECT am.context_window, am.max_output, am.tools, am.vision, am.structured_output, am.speeds, am.efforts
		FROM account_models am
		JOIN accounts a ON a.id = am.account_id AND a.enabled AND a.engine = $1
		WHERE am.model = $2`, engine, model)
	if err != nil {
		return engines.EffectiveCapabilities(engine, nil)
	}
	defer rows.Close()
	var merged []engines.EngineCapabilities
	for rows.Next() {
		var ctxWin, maxOut *int
		var tools, vision, structOut *bool
		var speeds, efforts []byte
		if err := rows.Scan(&ctxWin, &maxOut, &tools, &vision, &structOut, &speeds, &efforts); err == nil {
			merged = append(merged, engines.EffectiveCapabilities(engine, &engines.ModelCapabilityOverride{
				MaxContextTokens: ctxWin,
				MaxOutputTokens:  maxOut,
				Tools:            tools,
				Vision:           vision,
				StructuredOutput: structOut,
				HasSpeed:         strings.Contains(string(speeds), `"priority"`) || strings.Contains(string(speeds), `"fast"`),
				HasEffort:        len(efforts) > 2,
			}))
		}
	}
	if len(merged) == 0 {
		return engines.EffectiveCapabilities(engine, nil)
	}
	return engines.MergeCapabilities(merged)
}

func mergeSpeedTiers(a, b []byte) json.RawMessage {
	type tier struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	var left, right []tier
	_ = json.Unmarshal(a, &left)
	_ = json.Unmarshal(b, &right)
	for _, candidate := range right {
		found := false
		for _, existing := range left {
			if existing.ID == candidate.ID {
				found = true
				break
			}
		}
		if !found {
			left = append(left, candidate)
		}
	}
	merged, err := json.Marshal(left)
	if err != nil {
		return a
	}
	return merged
}

func (s *Store) ValidateTargetModel(ctx context.Context, engine, model string, allowCustom bool, effort, speed string) (bool, error) {
	var known bool
	err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM accounts a JOIN account_models m ON m.account_id=a.id WHERE a.engine=$1)`, engine).Scan(&known)
	if err != nil || !known {
		return !known, err
	}
	var exists, supportsEffort, supportsFast bool
	err = s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM accounts a JOIN account_models m ON m.account_id=a.id WHERE a.engine=$1 AND a.enabled AND m.model=$2), EXISTS(SELECT 1 FROM accounts a JOIN account_models m ON m.account_id=a.id WHERE a.engine=$1 AND a.enabled AND m.model=$2 AND m.efforts @> to_jsonb(ARRAY[$3]::text[])), EXISTS(SELECT 1 FROM accounts a JOIN account_models m ON m.account_id=a.id WHERE a.engine=$1 AND a.enabled AND m.model=$2 AND m.speeds @> '[{"id":"priority"}]'::jsonb)`, engine, model, effort).Scan(&exists, &supportsEffort, &supportsFast)
	if err != nil {
		return false, err
	}
	if !exists && allowCustom && engine == "claude_code" {
		exists = true
		supportsEffort = effort == "" || contains([]string{"low", "medium", "high", "xhigh", "max"}, effort)
	}
	return exists && (effort == "" || supportsEffort) && (speed != "fast" || supportsFast), nil
}

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}
