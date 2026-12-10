import { useEffect, useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { KeyRound, Play, Route as RouteIcon } from 'lucide-react'
import type { Profile } from '../../api'
import {
  Button,
  Card,
  CodeBlock,
  CopyText,
  Field,
  Select,
  Skeleton,
  type CodeTab,
} from '../../components'
import { setPreselectedPlaygroundApp } from '../playground/storage'
import type { AdminAppKeyRecord } from './types'

export interface AppQuickStartTabProps {
  appId: string
  keys: AdminAppKeyRecord[]
  profiles: Profile[]
  profilesLoading: boolean
  onOpenKeysTab: () => void
}

export function AppQuickStartTab({
  appId,
  keys,
  profiles,
  profilesLoading,
  onOpenKeysTab,
}: AppQuickStartTabProps) {
  const navigate = useNavigate()
  const [selectedProfile, setSelectedProfile] = useState('')

  useEffect(() => {
    if (!selectedProfile && profiles.length > 0) {
      setSelectedProfile(profiles[0].name)
    } else if (
      selectedProfile &&
      profiles.length > 0 &&
      !profiles.some((p) => p.name === selectedProfile)
    ) {
      setSelectedProfile(profiles[0].name)
    }
  }, [profiles, selectedProfile])

  const gatewayOrigin =
    typeof window !== 'undefined' ? window.location.origin : 'http://localhost:8080'
  const baseUrl = `${gatewayOrigin}/v1`
  const activeKey = keys.find((k) => !k.revoked_at)
  const maskedKey = activeKey ? `${activeKey.prefix}••••` : 'gwk_••••••••'
  const profileName = selectedProfile || '<PROFILE>'

  const codeTabs: CodeTab[] = [
    {
      id: 'curl',
      label: 'curl',
      code: `curl ${baseUrl}/chat/completions \\
  -H "Authorization: Bearer ${maskedKey}" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "${profileName}",
    "messages": [{"role": "user", "content": "Hello"}]
  }'`,
    },
    {
      id: 'python',
      label: 'Python (openai SDK)',
      code: `from openai import OpenAI

client = OpenAI(
    base_url="${baseUrl}",
    api_key="${maskedKey}",
)

response = client.chat.completions.create(
    model="${profileName}",
    messages=[{"role": "user", "content": "Hello"}],
)
print(response.choices[0].message.content)`,
    },
    {
      id: 'typescript',
      label: 'TypeScript',
      code: `import OpenAI from "openai";

const client = new OpenAI({
  baseURL: "${baseUrl}",
  apiKey: "${maskedKey}",
});

const response = await client.chat.completions.create({
  model: "${profileName}",
  messages: [{ role: "user", content: "Hello" }],
});
console.log(response.choices[0]?.message.content);`,
    },
    {
      id: 'agent-task',
      label: 'Agent task (curl)',
      code: `# Submit an async agent task (pass session_id to continue a conversation)
TASK=$(curl -sS ${baseUrl}/tasks \\
  -H "Authorization: Bearer ${maskedKey}" \\
  -H "Content-Type: application/json" \\
  -d '{
    "profile": "${profileName}",
    "input": { "instructions": "Review this repository and summarize key changes" }
  }')
echo "$TASK"

# Fetch result & artifacts or stream live events via:
# GET ${baseUrl}/tasks/<TASK_ID>
# GET ${baseUrl}/tasks/<TASK_ID>/events`,
    },
  ]

  function handleTryInPlayground() {
    setPreselectedPlaygroundApp(appId)
    void navigate({
      to: '/playground',
      search: { profile: selectedProfile || undefined },
    })
  }

  return (
    <div className="g-quickstart-stack">
      <Card
        title="Connection details"
        description="Point any OpenAI-compatible client or async script here. Pass the Profile name below as model (for /v1/chat/completions) or profile (for /v1/tasks); optionally send X-Session-Id to reuse context."
        action={
          <Button
            variant="primary"
            icon={<Play size={15} />}
            onClick={handleTryInPlayground}
          >
            Try it
          </Button>
        }
      >
        <div className="g-quickstart-grid">
          <div className="g-quickstart-item">
            <span className="g-field-label">Gateway URL</span>
            <div>
              <CopyText value={baseUrl} label="gateway URL" />
            </div>
            <span className="g-field-hint">OpenAI-compatible base URL</span>
          </div>

          <div className="g-quickstart-item">
            <span className="g-field-label">App key</span>
            <div>
              <code className="g-copy">{maskedKey}</code>
            </div>
            <span className="g-field-hint">
              {activeKey ? (
                'Replace with the full key saved at creation.'
              ) : (
                <>
                  No active key yet.{' '}
                  <button
                    type="button"
                    className="g-inline-link"
                    style={{ border: 0, background: 'transparent', padding: 0 }}
                    onClick={onOpenKeysTab}
                  >
                    Create a key
                  </button>
                </>
              )}
            </span>
          </div>

          <div className="g-quickstart-item">
            {profilesLoading ? (
              <Field label="Profile">
                <Skeleton height={38} />
              </Field>
            ) : profiles.length > 0 ? (
              <Field label="Profile" htmlFor="quickstart-profile">
                <Select
                  id="quickstart-profile"
                  label="Profile"
                  value={selectedProfile}
                  onChange={setSelectedProfile}
                  options={profiles.map((p) => ({
                    value: p.name,
                    label: p.name,
                  }))}
                />
              </Field>
            ) : (
              <div className="g-quickstart-item">
                <span className="g-field-label">Profile</span>
                <span className="g-field-hint">
                  No profiles yet.{' '}
                  <Link to="/profiles" className="g-inline-link">
                    Create a profile
                  </Link>
                </span>
              </div>
            )}
          </div>
        </div>
      </Card>

      {!activeKey && (
        <div className="g-notice-inline is-info">
          <span className="g-notice-lead">
            <KeyRound size={15} aria-hidden="true" style={{ flexShrink: 0, marginTop: 2 }} />
            <span>
              This app does not have an active key yet. Create one in the Keys tab before calling the
              gateway.
            </span>
          </span>
          <Button size="sm" variant="secondary" onClick={onOpenKeysTab}>
            Go to Keys
          </Button>
        </div>
      )}

      {!profilesLoading && profiles.length === 0 && (
        <div className="g-notice-inline is-warn">
          <span className="g-notice-lead">
            <RouteIcon size={15} aria-hidden="true" style={{ flexShrink: 0, marginTop: 2 }} />
            <span>
              No routing profiles exist yet. Create a profile so this app has a target name to call.
            </span>
          </span>
          <Link to="/profiles">
            <Button size="sm" variant="secondary">
              Create profile
            </Button>
          </Link>
        </div>
      )}

      <CodeBlock tabs={codeTabs} label="Quick start snippet" />
    </div>
  )
}
