import React from 'react'
import { createRoot } from 'react-dom/client'
import { AuthScreen, api } from '../shared/api.jsx'

function LoginApp() {
  return <AuthScreen onLogin={(out) => {
    api.token = out.token
    localStorage.setItem('nf_token', out.token)
    window.location.href = out.user.role === 'admin' ? '/admin/' : '/app/'
  }} />
}

createRoot(document.getElementById('root')).render(<LoginApp />)
