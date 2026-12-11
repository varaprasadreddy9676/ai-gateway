import { useMemo, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus, Route as RouteIcon } from 'lucide-react'
import { toast } from 'sonner'
import { useAuth } from '../app/AuthContext'
import { createApi, type Profile } from '../api'
import {
  Button,
  Card,
  EmptyState,
  ErrorCard,
  FlowGuide,
  PageHeader,
  SearchInput,
  Skeleton,
} from '../components'
import { getAdminToken } from '../lib/auth'
import { ProfileCard } from './profiles/ProfileCard'
import { ProfileEditorSheet } from './profiles/ProfileEditorSheet'
import './apps-profiles-playground.css'

export function ProfilesPage() {
  const { canManageProfiles } = useAuth()
  const token = getAdminToken()
  const api = useMemo(() => createApi(token), [token])
  const queryClient = useQueryClient()

  const [search, setSearch] = useState('')
  const [editorMode, setEditorMode] = useState<Profile | 'new' | null>(null)
  const [deleteError, setDeleteError] = useState<unknown>(null)
  const [failedDeleteProfile, setFailedDeleteProfile] = useState<Profile | null>(null)

  const profilesQuery = useQuery({
    queryKey: ['profiles'],
    queryFn: ({ signal }) => api.profiles(signal),
  })

  const accountsQuery = useQuery({
    queryKey: ['accounts'],
    queryFn: ({ signal }) => api.accounts(signal),
  })

  const profiles = profilesQuery.data ?? []
  const accounts = accountsQuery.data ?? []

  const filteredProfiles = useMemo(() => {
    const q = search.trim().toLowerCase()
    if (!q) return profiles
    return profiles.filter(
      (p) =>
        p.name.toLowerCase().includes(q) ||
        p.kind.toLowerCase().includes(q) ||
        p.targets.some((t) => `${t.engine} ${t.model}`.toLowerCase().includes(q)),
    )
  }, [profiles, search])

  async function handleDelete(profile: Profile) {
    try {
      setDeleteError(null)
      setFailedDeleteProfile(null)
      await api.deleteProfile(profile.id)
      await queryClient.invalidateQueries({ queryKey: ['profiles'] })
      toast.success(`Deleted profile "${profile.name}"`)
    } catch (err) {
      setDeleteError(err)
      setFailedDeleteProfile(profile)
      toast.error(err instanceof Error ? err.message : 'Could not delete profile')
      throw err
    }
  }

  return (
    <>
      <PageHeader
        title="Profiles"
        description="Named routes your apps pass instead of hardcoding a vendor model (model for chat or profile for agent tasks). Targets run in order with automatic fallback."
        action={
          <Button
            variant="primary"
            icon={<Plus size={15} />}
            disabled={!canManageProfiles}
            onClick={() => setEditorMode('new')}
          >
            New profile
          </Button>
        }
      />

      <FlowGuide active="profiles" counts={{ profiles: profiles.length }} />

      {Boolean(profilesQuery.error) && (
        <ErrorCard
          title="Could not load profiles"
          error={profilesQuery.error}
          onRetry={() => void profilesQuery.refetch()}
        />
      )}

      {Boolean(deleteError) && (
        <ErrorCard
          title="Could not delete profile"
          error={deleteError}
          onRetry={
            failedDeleteProfile
              ? () => {
                  void handleDelete(failedDeleteProfile).catch(() => undefined)
                }
              : undefined
          }
        />
      )}

      {!profilesQuery.isLoading && profiles.length > 0 && (
        <div className="g-toolbar">
          <div className="g-toolbar-search">
            <SearchInput
              value={search}
              onChange={setSearch}
              placeholder="Search profiles, engines, or models…"
              aria-label="Search profiles"
            />
          </div>
          <span className="g-toolbar-meta">
            {filteredProfiles.length}{' '}
            {filteredProfiles.length === 1 ? 'profile' : 'profiles'}
          </span>
        </div>
      )}

      {profilesQuery.isLoading ? (
        <div className="g-profiles-grid" aria-busy="true" aria-label="Loading profiles">
          {Array.from({ length: 3 }, (_, idx) => (
            <Card key={idx}>
              <div className="g-form-stack">
                <Skeleton height={22} width="45%" />
                <Skeleton height={34} />
                <Skeleton height={28} />
              </div>
            </Card>
          ))}
        </div>
      ) : profiles.length === 0 && !profilesQuery.error ? (
        <Card>
          <EmptyState
            icon={<RouteIcon size={20} />}
            title="No profiles yet"
            description="Create a routing profile to give your apps a stable name and fallback chain."
            action={
              <Button
                variant="primary"
                icon={<Plus size={15} />}
                onClick={() => setEditorMode('new')}
              >
                New profile
              </Button>
            }
          />
        </Card>
      ) : filteredProfiles.length === 0 ? (
        <Card>
          <EmptyState
            icon={<RouteIcon size={20} />}
            title="No matching profiles"
            description="Try a different search term or clear your filter."
            action={
              <Button variant="secondary" onClick={() => setSearch('')}>
                Clear search
              </Button>
            }
          />
        </Card>
      ) : (
        <div className="g-profiles-grid">
          {filteredProfiles.map((profile) => (
            <ProfileCard
              key={profile.id}
              profile={profile}
              accounts={accounts}
              onEdit={(p) => setEditorMode(p)}
              onDelete={handleDelete}
            />
          ))}
        </div>
      )}

      <ProfileEditorSheet
        mode={editorMode}
        accounts={accounts}
        accountsLoading={accountsQuery.isLoading}
        api={api}
        onClose={() => setEditorMode(null)}
      />
    </>
  )
}
