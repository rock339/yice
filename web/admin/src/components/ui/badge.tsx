import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

const badgeVariants = cva(
  'inline-flex items-center rounded-full border px-2 py-0.5 text-xs font-medium leading-5',
  {
    variants: {
      variant: {
        neutral: 'border-border bg-secondary text-muted-foreground',
        ok: 'border-transparent bg-ok-bg text-ok',
        warn: 'border-transparent bg-warn-bg text-warn',
        danger: 'border-transparent bg-danger-bg text-danger',
      },
    },
    defaultVariants: {
      variant: 'neutral',
    },
  },
)

export interface BadgeProps extends React.HTMLAttributes<HTMLSpanElement>, VariantProps<typeof badgeVariants> {}

export function Badge({ className, variant, ...props }: BadgeProps) {
  return <span className={cn(badgeVariants({ variant }), className)} {...props} />
}
