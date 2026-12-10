import { Link } from '@tanstack/react-router'
import { Compass } from 'lucide-react'
import { Button, Card, EmptyState, PageHeader } from '../components'

export function NotFoundPage() {
  return (
    <div className="g-shell">
      <main className="g-page" style={{ minHeight: '100dvh', justifyContent: 'center' }}>
        <PageHeader
          title="Page not found"
          description="This console route does not exist or may have moved."
        />
        <Card>
          <EmptyState
            icon={<Compass size={20} />}
            title="Nothing at this address"
            description="Head back to Home or use ⌘K to jump directly to a console page."
            action={
              <Link to="/">
                <Button variant="primary">Back to Home</Button>
              </Link>
            }
          />
        </Card>
      </main>
    </div>
  )
}
