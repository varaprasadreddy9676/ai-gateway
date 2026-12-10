import { useNavigate, useSearch } from '@tanstack/react-router'
import { Activity } from 'lucide-react'
import { Card, EmptyState, PageHeader, Tabs, type TabItem } from '../components'

export type ActivityTab = 'requests' | 'tasks' | 'usage'

const ACTIVITY_TABS: TabItem<ActivityTab>[] = [
  { value: 'requests', label: 'Requests' },
  { value: 'tasks', label: 'Agent tasks' },
  { value: 'usage', label: 'Usage' },
]

export function ActivityPage() {
  const search = useSearch({ from: '/activity' })
  const navigate = useNavigate()
  const tab: ActivityTab = search.tab ?? 'requests'

  return (
    <>
      <PageHeader
        title="Activity"
        description="Inspect model requests, agent task traces, and aggregated usage over time."
      />
      <Tabs
        items={ACTIVITY_TABS}
        value={tab}
        onChange={(next) =>
          void navigate({ to: '/activity', search: { tab: next } })
        }
        ariaLabel="Activity sections"
      />
      <Card>
        <EmptyState
          icon={<Activity size={20} />}
          title="Coming together"
          description={`The ${tab} view is arriving in part 2 with live filters, trace sheets, and charts.`}
        />
      </Card>
    </>
  )
}
