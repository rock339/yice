import * as React from 'react'
import { cva, type VariantProps } from 'class-variance-authority'
import { cn } from '@/lib/utils'

const alertVariants = cva('flex w-full items-start gap-3 rounded-ds border px-3.5 py-3 text-sm', {
  variants: {
    variant: {
      default: 'border-border bg-card text-foreground',
      error: 'border-transparent bg-danger-bg text-danger',
      success: 'border-transparent bg-ok-bg text-ok',
      warning: 'border-transparent bg-warn-bg text-warn',
    },
  },
  defaultVariants: {
    variant: 'default',
  },
})

export interface AlertProps extends React.HTMLAttributes<HTMLDivElement>, VariantProps<typeof alertVariants> {}

export function Alert({ className, variant, ...props }: AlertProps) {
  return <div className={cn(alertVariants({ variant }), className)} {...props} />
}
