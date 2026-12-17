import * as React from 'react'
import { cn } from '@/lib/utils'

export const Input = React.forwardRef<HTMLInputElement, React.InputHTMLAttributes<HTMLInputElement>>(
  ({ className, type, ...props }, ref) => (
    <input
      ref={ref}
      type={type ?? 'text'}
      className={cn(
        'flex min-h-11 w-full rounded-ds border border-input bg-card px-3 py-2 text-[15px] text-foreground placeholder:text-muted-foreground/75 aria-[invalid=true]:border-danger disabled:cursor-not-allowed disabled:opacity-55',
        className,
      )}
      {...props}
    />
  ),
)
Input.displayName = 'Input'
