-- +goose Up
ALTER TABLE accounts DROP CONSTRAINT accounts_engine_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_engine_check CHECK(engine IN (
  'codex', 'claude_code', 'agy', 'custom',
  'openai', 'anthropic', 'gemini', 'ollama', 'openai_compatible'
));

-- +goose Down
ALTER TABLE accounts DROP CONSTRAINT accounts_engine_check;
ALTER TABLE accounts ADD CONSTRAINT accounts_engine_check CHECK(engine IN (
  'codex', 'claude_code', 'agy',
  'openai', 'anthropic', 'gemini', 'ollama', 'openai_compatible'
));
