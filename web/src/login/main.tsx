import React from 'react'
import { createRoot } from 'react-dom/client'
import { AuthScreen } from '../shared/api'

function LoginApp() {
  return (
    <AuthScreen
      onLogin={(out) => {
        window.location.href = out.user.role === 'admin' ? '/admin/' : '/app/'
      }}
    />
  )
}

createRoot(document.getElementById('root')!).render(<LoginApp />)
