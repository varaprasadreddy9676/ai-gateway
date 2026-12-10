import { forwardRef, type InputHTMLAttributes } from 'react'
import { Search, X } from 'lucide-react'
import { IconButton } from './IconButton'
import { Kbd } from './Kbd'
import { TextInput } from './TextInput'

export interface SearchInputProps
  extends Omit<InputHTMLAttributes<HTMLInputElement>, 'value' | 'onChange' | 'type'> {
  value: string
  onChange: (value: string) => void
  shortcut?: string
  onClear?: () => void
}

export const SearchInput = forwardRef<HTMLInputElement, SearchInputProps>(function SearchInput(
  {
    value,
    onChange,
    shortcut,
    onClear,
    placeholder = 'Search…',
    'aria-label': ariaLabel = 'Search',
    ...rest
  },
  ref,
) {
  return (
    <TextInput
      ref={ref}
      type="search"
      value={value}
      onChange={(e) => onChange(e.target.value)}
      placeholder={placeholder}
      aria-label={ariaLabel}
      iconLeft={<Search size={15} />}
      rightSlot={
        value ? (
          <IconButton
            aria-label="Clear search"
            size="sm"
            variant="ghost"
            onClick={() => {
              onChange('')
              onClear?.()
            }}
          >
            <X size={14} />
          </IconButton>
        ) : shortcut ? (
          <Kbd>{shortcut}</Kbd>
        ) : undefined
      }
      {...rest}
    />
  )
})
