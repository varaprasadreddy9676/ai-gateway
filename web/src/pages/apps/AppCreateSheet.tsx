import { useEffect, useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import type { Api, Application } from '../../api'
import { Button, ErrorCard, Field, Sheet, TextInput } from '../../components'

export interface AppCreateSheetProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  api: Api
  onCreated: (app: Application) => void
}

export function AppCreateSheet({ open, onOpenChange, api, onCreated }: AppCreateSheetProps) {
  const queryClient = useQueryClient()
  const [name, setName] = useState('')
  const [group, setGroup] = useState('')
  const [error, setError] = useState<unknown>(null)

  useEffect(() => {
    if (open) {
      setName('')
      setGroup('')
      setError(null)
    }
  }, [open])

  const createMutation = useMutation({
    mutationFn: () =>
      api.createApplication({
        name: name.trim(),
        ...(group.trim() ? { group_name: group.trim() } : {}),
      }),
    onSuccess: async (created) => {
      await queryClient.invalidateQueries({ queryKey: ['applications'] })
      await queryClient.invalidateQueries({ queryKey: ['application-details'] })
      toast.success(`Created app "${created.name}"`)
      onOpenChange(false)
      onCreated(created)
    },
    onError: (err) => {
      setError(err)
      toast.error(err instanceof Error ? err.message : 'Could not create app')
    },
  })

  const canSubmit = name.trim().length > 0 && !createMutation.isPending

  function handleSubmit(e: FormEvent) {
    e.preventDefault()
    if (!canSubmit) return
    setError(null)
    createMutation.mutate()
  }

  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        if (!createMutation.isPending) onOpenChange(next)
      }}
      title="Create app"
      description="Create an identity for a service or script, then issue keys and choose allowed accounts."
      footer={
        <>
          <Button
            variant="ghost"
            disabled={createMutation.isPending}
            onClick={() => onOpenChange(false)}
          >
            Cancel
          </Button>
          <Button
            type="submit"
            form="create-app-form"
            variant="primary"
            loading={createMutation.isPending}
            disabled={!canSubmit}
          >
            Create app
          </Button>
        </>
      }
    >
      <form id="create-app-form" className="g-form-stack" onSubmit={handleSubmit}>
        {Boolean(error) && (
          <ErrorCard
            title="Could not create app"
            error={error}
            onRetry={() => {
              if (!canSubmit) return
              setError(null)
              createMutation.mutate()
            }}
          />
        )}

        <Field label="App name" htmlFor="new-app-name" required>
          <TextInput
            id="new-app-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="e.g. Support bot, CI reviewer"
            autoFocus
            required
          />
        </Field>

        <Field
          label="Group"
          htmlFor="new-app-group"
          hint="Optional label for organizing apps by team or environment."
        >
          <TextInput
            id="new-app-group"
            value={group}
            onChange={(e) => setGroup(e.target.value)}
            placeholder="e.g. production"
          />
        </Field>
      </form>
    </Sheet>
  )
}
