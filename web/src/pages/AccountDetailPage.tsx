import { Link, useParams } from '@tanstack/react-router'
import { ShieldCheck } from 'lucide-react'
import { Button, Card, EmptyState, PageHeader } from '../components'

export function AccountDetailPage() {
  const { accountId } = useParams({ from: '/accounts/$accountId' })

  return (
    <>
      <PageHeader
        title="Account details"
        description="Inspect account connection state, model catalog, and recent execution activity."
        breadcrumbs={[{ label: 'Accounts', to: '/accounts' }, { label: accountId }]}
        action={
          <Link to="/accounts">
            <Button variant="secondary">Back to accounts</Button>
          </Link>
        }
      />
      <Card>
        <EmptyState
          icon={<ShieldCheck size={20} />}
          title="Coming together"
          description="Detailed account diagnostics and model catalog controls are arriving in part 2."
        />
      </Card>
    </>
  )
}
