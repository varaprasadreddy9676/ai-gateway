import { useNavigate, useSearch } from '@tanstack/react-router'
import { Settings2 } from 'lucide-react'
import { Card, EmptyState, PageHeader, Tabs, type TabItem } from '../components'

export type SystemTab = 'services' | 'settings' | 'setup'

const SYSTEM_TABS: TabItem<SystemTab>[] = [
  { value: 'services', label: 'Services' },
  { value: 'settings', label: 'Settings' },
  { value: 'setup', label: 'Setup' },
]

export function SystemPage() {
  const search = useSearch({ from: '/system' })
  const navigate = useNavigate()
  const tab: SystemTab = search.tab ?? 'services'

  return (
    <>
      <PageHeader
        title="System"
        description="Inspect gateway services, installed engines, console preferences, and guided setup."
      />
      <Tabs
        items={SYSTEM_TABS}
        value={tab}
        onChange={(next) =>
          void navigate({ to: '/system', search: { tab: next } })
        }
        ariaLabel="System sections"
      />
      <Card>
        <EmptyState
          icon={<Settings2 size={20} />}
          title="Coming together"
          description={`The ${tab} view is arriving in part 2.`}
        />
      </Card>
    </>
  )
}
