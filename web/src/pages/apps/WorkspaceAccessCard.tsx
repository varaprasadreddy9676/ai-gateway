import { useEffect, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { FolderLock, ShieldAlert } from 'lucide-react'
import { toast } from 'sonner'
import type { Api, Application, WorkspaceAccessInfo } from '../../api'
import { useAuth } from '../../app/AuthContext'
import {
  Banner,
  Button,
  Card,
  ConfirmDialog,
  Field,
  Select,
  StatusPill,
  TextInput,
} from '../../components'

export interface WorkspaceAccessCardProps {
  app: Application
  api: Api
}

export function WorkspaceAccessCard({ app, api }: WorkspaceAccessCardProps) {
  const { isAdmin, canManageApps } = useAuth()
  const qc = useQueryClient()

  const accessQuery = useQuery({
    queryKey: ['workspace-access', app.id],
    queryFn: ({ signal }) => api.workspaceAccess(app.id, signal),
  })

  const [mode, setMode] = useState(app.workspace_access_mode || 'none')
  const [uid, setUid] = useState(String(app.workspace_runner_uid ?? 1000))
  const [gid, setGid] = useState(String(app.workspace_runner_gid ?? 1000))
  const [selectedRoot, setSelectedRoot] = useState('')
  const [relPath, setRelPath] = useState('')

  useEffect(() => {
    setMode(accessQuery.data?.mode || app.workspace_access_mode || 'none')
    setUid(String(accessQuery.data?.runner_uid ?? app.workspace_runner_uid ?? 1000))
    setGid(String(accessQuery.data?.runner_gid ?? app.workspace_runner_gid ?? 1000))
  }, [accessQuery.data, app.workspace_access_mode, app.workspace_runner_uid, app.workspace_runner_gid])

  const readRoot = accessQuery.data?.roots?.read_root || ''
  const writeRoot = accessQuery.data?.roots?.write_root || ''

  useEffect(() => {
    if (mode === 'acl_write' && writeRoot) {
      setSelectedRoot(writeRoot)
    } else if (!selectedRoot) {
      setSelectedRoot(readRoot || writeRoot || '')
    }
  }, [mode, readRoot, writeRoot, selectedRoot])

  const uidNum = Number(uid)
  const gidNum = Number(gid)
  const idsValid =
    uid.trim() !== '' &&
    gid.trim() !== '' &&
    Number.isInteger(uidNum) &&
    Number.isInteger(gidNum) &&
    uidNum >= 0 &&
    gidNum >= 0

  const dirty =
    mode !== (accessQuery.data?.mode || app.workspace_access_mode || 'none') ||
    uidNum !== (accessQuery.data?.runner_uid ?? app.workspace_runner_uid ?? 1000) ||
    gidNum !== (accessQuery.data?.runner_gid ?? app.workspace_runner_gid ?? 1000)

  const saveSettingsMutation = useMutation({
    mutationFn: () =>
      api.request(`/admin/v1/applications/${encodeURIComponent(app.id)}`, {
        method: 'PUT',
        body: JSON.stringify({
          name: app.name,
          ...(app.group_name ? { group_name: app.group_name } : {}),
          disabled: app.disabled,
          workspace_access_mode: mode,
          workspace_runner_uid: uidNum,
          workspace_runner_gid: gidNum,
        }),
      }),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: ['applications'] })
      await qc.invalidateQueries({ queryKey: ['application-details', app.id] })
      await qc.invalidateQueries({ queryKey: ['workspace-access', app.id] })
      toast.success('Workspace access settings saved')
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : 'Failed to save workspace access'),
  })

  const applyMutation = useMutation({
    mutationFn: () =>
      api.applyWorkspaceAccess(app.id, {
        root: selectedRoot,
        path: relPath.trim(),
        recursive: true,
      }),
    onSuccess: async (op) => {
      await qc.invalidateQueries({ queryKey: ['workspace-access', app.id] })
      toast.success(`Prepared ACLs (${op.dirs_updated} dirs, ${op.files_updated} files)`)
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : 'Could not prepare ACLs'),
  })

  const lastOp = (accessQuery.data as WorkspaceAccessInfo | undefined)?.last_operation
  const savedMode = accessQuery.data?.mode || app.workspace_access_mode || 'none'
  const rootOptions = [
    ...(readRoot ? [{ value: readRoot, label: `Read root (${readRoot})` }] : []),
    ...(writeRoot ? [{ value: writeRoot, label: `Writable root (${writeRoot})` }] : []),
  ]
  const canPrepare =
    isAdmin &&
    savedMode !== 'none' &&
    Boolean(selectedRoot) &&
    (savedMode !== 'acl_write' || relPath.trim().length > 0) &&
    !dirty

  return (
    <Card
      title="Workspace access"
      description="Prepare POSIX read or write ACLs so the runner container UID can traverse application workspaces."
      action={
        <StatusPill
          status={savedMode === 'none' ? 'unknown' : 'connected'}
          label={savedMode === 'none' ? 'Manual (none)' : savedMode}
        />
      }
    >
      <div className="g-form-stack">
        <div className="g-form-row">
          <Field label="Access mode" htmlFor="ws-access-mode">
            <Select
              id="ws-access-mode"
              value={mode}
              disabled={!canManageApps}
              onChange={setMode}
              options={[
                { value: 'none', label: 'None (manual permissions)' },
                { value: 'acl_read', label: 'Read-only ACL (rX)' },
                { value: 'acl_write', label: 'Read/write ACL (rwX)' },
              ]}
            />
          </Field>
          <Field label="Runner UID" htmlFor="ws-runner-uid" error={idsValid ? undefined : 'Must be >= 0'}>
            <TextInput
              id="ws-runner-uid"
              type="number"
              min={0}
              disabled={!canManageApps}
              value={uid}
              onChange={(e) => setUid(e.target.value)}
            />
          </Field>
          <Field label="Runner GID" htmlFor="ws-runner-gid" error={idsValid ? undefined : 'Must be >= 0'}>
            <TextInput
              id="ws-runner-gid"
              type="number"
              min={0}
              disabled={!canManageApps}
              value={gid}
              onChange={(e) => setGid(e.target.value)}
            />
          </Field>
        </div>

        {mode === 'acl_write' && (
          <Banner
            tone="warning"
            art={null}
            dismissible={false}
            title="Write ACLs require an explicit path"
            description="Read/write ACLs are granted only to a specific relative job path inside the writable root and are always recorded in the admin audit log."
          />
        )}

        <div>
          <Button
            type="button"
            variant="secondary"
            disabled={!canManageApps || !dirty || !idsValid || saveSettingsMutation.isPending}
            loading={saveSettingsMutation.isPending}
            onClick={() => saveSettingsMutation.mutate()}
          >
            Save access policy
          </Button>
        </div>

        <div style={{ borderTop: '1px solid var(--border-subtle)', paddingTop: 'var(--space-4)', display: 'flex', flexDirection: 'column', gap: 'var(--space-3)' }}>
          <div style={{ fontSize: 'var(--text-xs)', color: 'var(--text-2)', display: 'flex', flexDirection: 'column', gap: 4 }}>
            <span>
              <strong>Configured read root:</strong>{' '}
              <code className="g-mono">{readRoot || 'Not configured (GW_WORKSPACE_ROOT)'}</code>
            </span>
            <span>
              <strong>Configured writable root:</strong>{' '}
              <code className="g-mono">{writeRoot || 'Not configured (GW_WORKSPACE_RW_ROOT)'}</code>
            </span>
          </div>

          <div className="g-form-row">
            <Field label="Target root" htmlFor="ws-apply-root">
              <Select
                id="ws-apply-root"
                value={selectedRoot}
                onChange={setSelectedRoot}
                disabled={!isAdmin || rootOptions.length === 0}
                options={rootOptions.length > 0 ? rootOptions : [{ value: '', label: 'No roots configured' }]}
              />
            </Field>
            <Field
              label="Relative workspace path"
              htmlFor="ws-apply-path"
              hint={savedMode === 'acl_write' ? 'Required for acl_write (e.g. job-123/source)' : 'Optional relative path inside root'}
            >
              <TextInput
                id="ws-apply-path"
                value={relPath}
                disabled={!isAdmin}
                onChange={(e) => setRelPath(e.target.value)}
                placeholder="job-123/source"
              />
            </Field>
          </div>

          <div style={{ display: 'flex', alignItems: 'center', gap: 'var(--space-3)', flexWrap: 'wrap' }}>
            <ConfirmDialog
              title="Apply filesystem ACLs?"
              description={`This will apply ${savedMode} POSIX ACLs for runner UID ${uidNum} inside ${selectedRoot}${relPath.trim() ? `/${relPath.trim()}` : ''}. The operation is audited.`}
              trigger={
                <>
                  <FolderLock size={14} aria-hidden="true" />
                  Prepare access
                </>
              }
              triggerVariant="primary"
              triggerSize="sm"
              confirmLabel="Apply ACLs"
              disabled={!canPrepare || applyMutation.isPending}
              onConfirm={async () => {
                await applyMutation.mutateAsync()
              }}
            />
            {dirty && (
              <span className="g-muted" style={{ fontSize: 'var(--text-xs)' }}>
                Save policy changes before running Prepare access.
              </span>
            )}
            {!isAdmin && (
              <span className="g-muted" style={{ fontSize: 'var(--text-xs)' }}>
                Admin role required to apply ACLs.
              </span>
            )}
          </div>
        </div>

        {lastOp && (
          <div style={{ background: 'var(--surface-2)', borderRadius: 'var(--radius-md)', padding: 'var(--space-3)', fontSize: 'var(--text-xs)', display: 'flex', flexDirection: 'column', gap: 4 }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', gap: 'var(--space-2)' }}>
              <strong>Last ACL operation</strong>
              <StatusPill status={lastOp.status === 'succeeded' ? 'connected' : 'failed'} label={lastOp.status} />
            </div>
            <div>
              Path: <code className="g-mono">{lastOp.resolved_path}</code> · {lastOp.dirs_updated} dirs, {lastOp.files_updated} files
            </div>
            <div className="g-muted" style={{ display: 'flex', justifyContent: 'space-between', flexWrap: 'wrap', gap: 8 }}>
              <span>
                By <code className="g-mono">{lastOp.actor}</code> · {new Date(lastOp.created_at).toLocaleString()}
              </span>
              <Link to="/system" search={{ tab: 'audit' } as never} className="g-inline-link">
                <ShieldAlert size={12} style={{ verticalAlign: -2, marginRight: 4 }} />
                View audit log
              </Link>
            </div>
          </div>
        )}
      </div>
    </Card>
  )
}
