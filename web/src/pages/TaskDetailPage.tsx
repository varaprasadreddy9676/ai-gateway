import { Link, useParams } from '@tanstack/react-router'
import { Activity } from 'lucide-react'
import { Button, Card, EmptyState, PageHeader } from '../components'

export function TaskDetailPage() {
  const { taskId } = useParams({ from: '/activity/tasks/$taskId' })

  return (
    <>
      <PageHeader
        title="Task trace"
        description="Full execution timeline, events, artifacts, and output for an agent task."
        breadcrumbs={[
          { label: 'Activity', to: '/activity' },
          { label: taskId },
        ]}
        action={
          <Link to="/activity" search={{ tab: 'tasks' }}>
            <Button variant="secondary">Back to Activity</Button>
          </Link>
        }
      />
      <Card>
        <EmptyState
          icon={<Activity size={20} />}
          title="Coming together"
          description="Task timeline and artifact inspection are arriving in part 2."
        />
      </Card>
    </>
  )
}
