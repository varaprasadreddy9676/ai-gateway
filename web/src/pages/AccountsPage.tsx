import { Link } from '@tanstack/react-router'
import { ShieldCheck } from 'lucide-react'
import { Button, Card, EmptyState, PageHeader } from '../components'

export function AccountsPage() {
  return (
    <>
      <PageHeader
        title="Accounts"
        description="Connect and monitor isolated execution identities across engines."
      />
      <Card>
        <EmptyState
          icon={<ShieldCheck size={20} />}
          title="Coming together"
          description="Account management and interactive sign-in flows are arriving in part 2."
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
