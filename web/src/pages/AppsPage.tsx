import { Link } from '@tanstack/react-router'
import { AppWindow } from 'lucide-react'
import { Button, Card, EmptyState, PageHeader } from '../components'

export function AppsPage() {
  return (
    <>
      <PageHeader
        title="Apps"
        description="Create application identities, issue API keys, and scope allowed accounts."
      />
      <Card>
        <EmptyState
          icon={<AppWindow size={20} />}
          title="Coming together"
          description="Application key management and access rules are arriving in part 2."
          action={
            <Link to="/">
              <Button variant="secondary">Back to Home</Button>
            </Link>
          }
        />
      </Card>
    </>
  )
}
