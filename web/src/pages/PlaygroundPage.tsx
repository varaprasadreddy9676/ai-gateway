import { Link } from '@tanstack/react-router'
import { Play } from 'lucide-react'
import { Button, Card, EmptyState, PageHeader } from '../components'

export function PlaygroundPage() {
  return (
    <>
      <PageHeader
        title="Playground"
        description="Test chat and agent task requests using real application authorization and routing."
      />
      <Card>
        <EmptyState
          icon={<Play size={20} />}
          title="Coming together"
          description="Interactive chat streaming, task inspection, and live event logs are arriving in part 2."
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
