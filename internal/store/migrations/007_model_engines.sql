-- +goose Up
ALTER TABLE accounts DROP CONSTRAINT accounts_engine_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_engine_check CHECK(engine IN ('codex','claude_code','agy','openai','anthropic','gemini','ollama','openai_compatible'));

-- +goose Down
DELETE FROM requests WHERE account_id IN (SELECT id FROM accounts WHERE engine IN ('openai','anthropic','gemini','ollama','openai_compatible'));
DELETE FROM sessions WHERE account_id IN (SELECT id FROM accounts WHERE engine IN ('openai','anthropic','gemini','ollama','openai_compatible'));
DELETE FROM tasks WHERE account_id IN (SELECT id FROM accounts WHERE engine IN ('openai','anthropic','gemini','ollama','openai_compatible'));
DELETE FROM profile_targets WHERE engine IN ('openai','anthropic','gemini','ollama','openai_compatible');
DELETE FROM accounts WHERE engine IN ('openai','anthropic','gemini','ollama','openai_compatible');
ALTER TABLE accounts DROP CONSTRAINT accounts_engine_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_engine_check CHECK(engine IN ('codex','claude_code','agy'));
