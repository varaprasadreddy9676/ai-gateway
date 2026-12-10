import { Bar, BarChart, CartesianGrid, Line, LineChart, ResponsiveContainer, Tooltip, XAxis, YAxis } from 'recharts'

type Bucket = { bucket?: string; timestamp?: string; requests?: number; failures?: number; tokens?: number }
type Count = { name: string; count: number }

export function ActivityLineChart({data,height=260}:{data:Bucket[];height?:number}) {
  return <ResponsiveContainer width="100%" height={height}><LineChart data={data}><CartesianGrid strokeDasharray="3 3" stroke="var(--border)"/><XAxis dataKey="bucket" tickFormatter={(v:string)=>new Date(v).toLocaleDateString()} stroke="var(--text-2)"/><YAxis allowDecimals={false} stroke="var(--text-2)"/><Tooltip/><Line type="monotone" dataKey="requests" stroke="var(--info)" strokeWidth={2} dot={false}/><Line type="monotone" dataKey="failures" stroke="var(--bad)" strokeWidth={2} dot={false}/></LineChart></ResponsiveContainer>
}

export function BreakdownBarChart({data}:{data:Count[]}) {
  return <ResponsiveContainer width="100%" height={Math.max(150,data.length*34)}><BarChart data={data} layout="vertical" margin={{left:16,right:12}}><XAxis type="number" allowDecimals={false}/><YAxis type="category" dataKey="name" width={110}/><Tooltip/><Bar dataKey="count" fill="var(--info)" radius={[0,3,3,0]}/></BarChart></ResponsiveContainer>
}
