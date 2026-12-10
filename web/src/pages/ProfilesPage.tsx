import { Link } from '@tanstack/react-router'
import { Route as RouteIcon } from 'lucide-react'
import { Button, Card, EmptyState, PageHeader } from '../components'

export function ProfilesPage() {
  return (
    <>
      <PageHeader
        title="Profiles"
        description="Define ordered routing targets that applications can call by profile name."
      />
      <Card>
        <EmptyState
          icon={<RouteIcon size={20} />}
          title="Coming together"
          description="Routing profile configuration and fallback target ordering are arriving in part 2."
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
