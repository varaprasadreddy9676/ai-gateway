import { getEngineMeta } from '../lib/engines'

export type ProviderMarkSize = 'sm' | 'md' | 'lg'

export interface ProviderMarkProps {
  engine?: string | null
  size?: ProviderMarkSize
  className?: string
  showTitle?: boolean
}

export function ProviderMark({
  engine,
  size = 'md',
  className = '',
  showTitle = true,
}: ProviderMarkProps) {
  const meta = getEngineMeta(engine)

  return (
    <span
      className={['g-provider', `g-provider-${size}`, className].filter(Boolean).join(' ')}
      style={{
        color: meta.color,
        backgroundColor: meta.bg,
        borderColor: `${meta.color}40`,
      }}
      title={showTitle ? meta.label : undefined}
      aria-label={meta.label}
      role="img"
    >
      {meta.shortName}
    </span>
  )
}

export const Avatar = ProviderMark
export type AvatarProps = ProviderMarkProps
