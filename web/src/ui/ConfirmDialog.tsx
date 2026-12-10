import { useState, type ReactNode } from 'react'
import { Dialog } from '@base-ui/react/dialog'
import { X } from 'lucide-react'

export function ConfirmDialog({ title, description, onConfirm, trigger, triggerClassName = 'button danger', confirmLabel = 'Confirm', disabled = false }: {
  title: string
  description: string
  onConfirm: () => void | Promise<void>
  trigger: ReactNode
  triggerClassName?: string
  confirmLabel?: string
  disabled?: boolean
}) {
  const [open, setOpen] = useState(false)
  return <>
    <button type="button" className={triggerClassName} disabled={disabled} onClick={() => setOpen(true)}>{trigger}</button>
    {open && <Dialog.Root open onOpenChange={setOpen}><Dialog.Portal><Dialog.Backdrop className="modal-backdrop"/><Dialog.Popup className="modal confirm-dialog" aria-labelledby="confirm-title">
      <div className="modal-head"><div><Dialog.Title id="confirm-title" className="dialog-title">{title}</Dialog.Title><Dialog.Description className="dialog-description">{description}</Dialog.Description></div><Dialog.Close className="icon-button" aria-label="Close"><X size={16}/></Dialog.Close></div>
      <div className="modal-actions confirm-actions"><button className="button" onClick={() => setOpen(false)}>Cancel</button><button className="button danger" onClick={() => { setOpen(false); void onConfirm() }}>{confirmLabel}</button></div>
    </Dialog.Popup></Dialog.Portal></Dialog.Root>}
  </>
}
