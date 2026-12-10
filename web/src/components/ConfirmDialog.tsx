import { useState, type ReactNode } from 'react'
import { Button, type ButtonVariant } from './Button'
import { Dialog } from './Dialog'

export interface ConfirmDialogProps {
  open?: boolean
  onOpenChange?: (open: boolean) => void
  trigger?: ReactNode
  triggerVariant?: ButtonVariant
  triggerSize?: 'sm' | 'md'
  title: string
  description: string
  confirmLabel?: string
  cancelLabel?: string
  tone?: 'danger' | 'primary'
  disabled?: boolean
  onConfirm: () => void | Promise<void>
}

export function ConfirmDialog({
  open: controlledOpen,
  onOpenChange,
  trigger,
  triggerVariant = 'danger',
  triggerSize = 'sm',
  title,
  description,
  confirmLabel = 'Confirm',
  cancelLabel = 'Cancel',
  tone = 'danger',
  disabled = false,
  onConfirm,
}: ConfirmDialogProps) {
  const [internalOpen, setInternalOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const open = controlledOpen ?? internalOpen
  const setOpen = onOpenChange ?? setInternalOpen

  async function handleConfirm() {
    setBusy(true)
    try {
      await onConfirm()
      setOpen(false)
    } finally {
      setBusy(false)
    }
  }

  return (
    <>
      {trigger !== undefined && (
        <Button
          variant={triggerVariant}
          size={triggerSize}
          disabled={disabled}
          onClick={() => setOpen(true)}
        >
          {trigger}
        </Button>
      )}
      <Dialog
        open={open}
        onOpenChange={(next) => {
          if (!busy) setOpen(next)
        }}
        size="sm"
        title={title}
        description={description}
        footer={
          <>
            <Button variant="ghost" disabled={busy} onClick={() => setOpen(false)}>
              {cancelLabel}
            </Button>
            <Button
              variant={tone === 'danger' ? 'danger' : 'primary'}
              loading={busy}
              onClick={() => void handleConfirm()}
            >
              {confirmLabel}
            </Button>
          </>
        }
      >
        <span className="g-field-hint">This action takes effect immediately.</span>
      </Dialog>
    </>
  )
}
