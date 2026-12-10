import { useState } from 'react'
import { Navigate, Route, Routes } from 'react-router-dom'
import { AppShell, Login } from './common'
import { Overview } from './Overview'
import { Accounts } from './Accounts'
import { Applications } from './Applications'
import { Profiles } from './Profiles'
import { Usage } from './Usage'
import { Playground } from './Playground'

export function App() {
  const [token, setToken] = useState(() => sessionStorage.getItem('gw-admin-token') ?? '')
  if (!token) return <Login onLogin={value => { sessionStorage.setItem('gw-admin-token', value); setToken(value) }}/>
  return <AppShell token={token} onLogout={() => { sessionStorage.removeItem('gw-admin-token'); setToken('') }}><Routes>
    <Route path="/" element={<Overview/>}/><Route path="/accounts" element={<Accounts/>}/><Route path="/applications" element={<Applications/>}/><Route path="/profiles" element={<Profiles/>}/><Route path="/usage" element={<Usage/>}/><Route path="/playground" element={<Playground/>}/><Route path="*" element={<Navigate to="/" replace/>}/>
  </Routes></AppShell>
}
