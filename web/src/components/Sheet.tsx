import type { ReactNode } from 'react'
import { Dialog as BaseDialog } from '@base-ui/react/dialog'
import { motion } from 'motion/react'
import { X } from 'lucide-react'

export interface SheetProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  title: ReactNode
  description?: ReactNode
  wide?: boolean
  footer?: ReactNode
  children: ReactNode
}

export function Sheet({
  open,
  onOpenChange,
  title,
  description,
  wide = false,
  footer,
  children,
}: SheetProps) {
  return (
    <BaseDialog.Root open={open} onOpenChange={(next) => onOpenChange(next)}>
      <BaseDialog.Portal>
        <BaseDialog.Backdrop className="g-backdrop" />
        <BaseDialog.Popup className={`g-sheet-positioner${wide ? ' is-wide' : ''}`}>
          <motion.div
            className="g-sheet-panel"
            initial={{ x: '100%', opacity: 0.6 }}
            animate={{ x: 0, opacity: 1 }}
            transition={{ type: 'spring', stiffness: 380, damping: 34, mass: 0.9 }}
          >
            <div className="g-dialog-head">
              <div>
                <BaseDialog.Title className="g-dialog-title">{title}</BaseDialog.Title>
                {description && (
                  <BaseDialog.Description className="g-dialog-desc">
                    {description}
                  </BaseDialog.Description>
                )}
              </div>
              <BaseDialog.Close
                className="g-icon-btn g-icon-btn-ghost g-icon-btn-sm"
                aria-label="Close panel"
                title="Close panel"
              >
                <X size={16} aria-hidden="true" />
              </BaseDialog.Close>
            </div>
            <div className="g-sheet-body">{children}</div>
            {footer && <div className="g-dialog-foot">{footer}</div>}
          </motion.div>
        </BaseDialog.Popup>
      </BaseDialog.Portal>
    </BaseDialog.Root>
  )
}
