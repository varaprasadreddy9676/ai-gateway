import { Link } from '@tanstack/react-router'
import { Home, Play } from 'lucide-react'
import { Button, Card, EmptyState, PageHeader } from '../components'

export function HomePage() {
  return (
    <>
      <PageHeader
        title="Home"
        description="Live operational summary of gateway traffic, accounts, and active tasks."
        action={
          <Link to="/playground">
            <Button variant="primary" icon={<Play size={15} />}>
              Open playground
            </Button>
          </Link>
        }
      />
      <Card>
        <EmptyState
          icon={<Home size={20} />}
          title="Coming together"
          description="The redesigned Home overview is being wired in the next step. Use the navigation bar or command palette to explore routes."
          action={
            <Link to="/accounts">
              <Button variant="secondary">View accounts</Button>
            </Link>
          }
        />
      </Card>
    </>
  )
}
