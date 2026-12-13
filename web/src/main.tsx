import React from 'react'
import { createRoot } from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { RouterProvider } from '@tanstack/react-router'
import { MotionConfig } from 'motion/react'
import { Toaster } from 'sonner'
import { useTheme } from './lib/useTheme'
import { installStaleBundleRecovery } from './lib/staleBundle'
import { router } from './router'
import './components/designme/designme.css'
import './styles/tokens.css'
import './styles/app.css'

installStaleBundleRecovery()

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 15_000,
      retry: 1,
      refetchOnWindowFocus: false,
    },
  },
})

function ConsoleApp() {
  const { resolvedTheme } = useTheme()

  return (
    <MotionConfig reducedMotion="user">
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
        <Toaster
          position="top-center"
          theme={resolvedTheme}
          toastOptions={{
            style: {
              background: 'var(--dm-raised)',
              color: 'var(--dm-fg)',
              border: '0',
              borderRadius: 'var(--dm-r-card)',
              boxShadow: 'var(--dm-shadow-toast)',
              fontFamily: 'var(--font-sans)',
            },
          }}
        />
      </QueryClientProvider>
    </MotionConfig>
  )
}

createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <ConsoleApp />
  </React.StrictMode>,
)
