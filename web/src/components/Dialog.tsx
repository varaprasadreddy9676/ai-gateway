import type { ReactNode } from 'react'
import { Dialog as BaseDialog } from '@base-ui/react/dialog'
import { motion } from 'motion/react'
import { X } from 'lucide-react'

export type DialogSize = 'sm' | 'md' | 'lg'

export interface DialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  title?: ReactNode
  description?: ReactNode
  size?: DialogSize
  hideHeader?: boolean
  ariaLabel?: string
  footer?: ReactNode
  children: ReactNode
}

export function Dialog({
  open,
  onOpenChange,
  title,
  description,
  size = 'md',
  hideHeader = false,
  ariaLabel,
  footer,
  children,
}: DialogProps) {
  return (
    <BaseDialog.Root open={open} onOpenChange={(next) => onOpenChange(next)}>
      <BaseDialog.Portal>
        <BaseDialog.Backdrop className="g-backdrop" />
        <BaseDialog.Popup className="g-dialog-positioner" aria-label={ariaLabel}>
          <motion.div
            className={`g-dialog-panel g-dialog-${size}`}
            initial={{ opacity: 0, scale: 0.96, y: 10 }}
            animate={{ opacity: 1, scale: 1, y: 0 }}
            transition={{ type: 'spring', stiffness: 420, damping: 32 }}
          >
            {!hideHeader && (
              <div className="g-dialog-head">
                <div>
                  {title && <BaseDialog.Title className="g-dialog-title">{title}</BaseDialog.Title>}
                  {description && (
                    <BaseDialog.Description className="g-dialog-desc">
                      {description}
                    </BaseDialog.Description>
                  )}
                </div>
                <BaseDialog.Close
                  className="g-icon-btn g-icon-btn-ghost g-icon-btn-sm"
                  aria-label="Close dialog"
                  title="Close dialog"
                >
                  <X size={16} aria-hidden="true" />
                </BaseDialog.Close>
              </div>
            )}
            <div className={hideHeader ? undefined : 'g-dialog-body'}>{children}</div>
            {footer && <div className="g-dialog-foot">{footer}</div>}
          </motion.div>
        </BaseDialog.Popup>
      </BaseDialog.Portal>
    </BaseDialog.Root>
  )
}
