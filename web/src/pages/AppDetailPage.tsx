import { Link, useParams } from '@tanstack/react-router'
import { AppWindow } from 'lucide-react'
import { Button, Card, EmptyState, PageHeader } from '../components'

export function AppDetailPage() {
  const { appId } = useParams({ from: '/apps/$appId' })

  return (
    <>
      <PageHeader
        title="App details"
        description="Manage keys, account allowlists, integration snippets, and app activity."
        breadcrumbs={[{ label: 'Apps', to: '/apps' }, { label: appId }]}
        action={
          <Link to="/apps">
            <Button variant="secondary">Back to apps</Button>
          </Link>
        }
      />
      <Card>
        <EmptyState
          icon={<AppWindow size={20} />}
          title="Coming together"
          description="Per-application configuration and key rotation are arriving in part 2."
        />
      </Card>
    </>
  )
}
