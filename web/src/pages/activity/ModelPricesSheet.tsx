import { useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Plus, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import type { Api, ModelPrice } from '../../api'
import {
  Button,
  Card,
  EmptyState,
  ErrorCard,
  Field,
  Sheet,
  SkeletonList,
  TextInput,
} from '../../components'

export interface ModelPricesSheetProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  api: Api
  canEdit: boolean
}

function usdPer1M(micros: number): string {
  const usd = micros / 1_000_000
  if (usd > 0 && usd < 0.01) return `$${usd.toFixed(4)}`
  return `$${usd.toFixed(2)}`
}

export function ModelPricesSheet({ open, onOpenChange, api, canEdit }: ModelPricesSheetProps) {
  const qc = useQueryClient()
  const [engine, setEngine] = useState('openai')
  const [model, setModel] = useState('')
  const [inMicros, setInMicros] = useState('2500000')
  const [outMicros, setOutMicros] = useState('10000000')
  const [cachedMicros, setCachedMicros] = useState('0')
  const [reasoningMicros, setReasoningMicros] = useState('0')

  const pricesQuery = useQuery({
    queryKey: ['model-prices'],
    queryFn: ({ signal }) => api.modelPrices(signal),
    enabled: open,
  })

  const createMutation = useMutation({
    mutationFn: () =>
      api.createModelPrice({
        engine: engine.trim(),
        model: model.trim(),
        input_micros_per_1m: Number(inMicros) || 0,
        output_micros_per_1m: Number(outMicros) || 0,
        cached_input_micros_per_1m: Number(cachedMicros) || 0,
        reasoning_micros_per_1m: Number(reasoningMicros) || 0,
      }),
    onSuccess: async () => {
      setModel('')
      await qc.invalidateQueries({ queryKey: ['model-prices'] })
      toast.success('Model price added')
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : 'Failed to save price'),
  })

  const deleteMutation = useMutation({
    mutationFn: (id: number) => api.deleteModelPrice(id),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: ['model-prices'] })
      toast.success('Model price removed')
    },
    onError: (err) => toast.error(err instanceof Error ? err.message : 'Failed to remove price'),
  })

  function handleSubmit(e: FormEvent) {
    e.preventDefault()
    if (!canEdit || !engine.trim() || !model.trim() || createMutation.isPending) return
    createMutation.mutate()
  }

  const items: ModelPrice[] = pricesQuery.data?.items ?? []

  return (
    <Sheet
      open={open}
      onOpenChange={onOpenChange}
      title="Model pricing table"
      description="Versioned per-1M token prices in USD micros used when a provider does not return billing cost."
    >
      <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--space-4)' }}>
        {canEdit && (
          <Card title="Add price rule">
            <form className="g-form-stack" onSubmit={handleSubmit}>
              <div className="g-form-row">
                <Field label="Engine" htmlFor="price-engine" required>
                  <TextInput
                    id="price-engine"
                    value={engine}
                    onChange={(e) => setEngine(e.target.value)}
                    placeholder="openai"
                  />
                </Field>
                <Field label="Model" htmlFor="price-model" required hint="Use * for engine wildcard">
                  <TextInput
                    id="price-model"
                    value={model}
                    onChange={(e) => setModel(e.target.value)}
                    placeholder="gpt-5"
                  />
                </Field>
              </div>
              <div className="g-form-row">
                <Field label="Input micros / 1M" htmlFor="price-in">
                  <TextInput id="price-in" type="number" min={0} value={inMicros} onChange={(e) => setInMicros(e.target.value)} />
                </Field>
                <Field label="Output micros / 1M" htmlFor="price-out">
                  <TextInput id="price-out" type="number" min={0} value={outMicros} onChange={(e) => setOutMicros(e.target.value)} />
                </Field>
              </div>
              <div className="g-form-row">
                <Field label="Cached input micros / 1M" htmlFor="price-cached">
                  <TextInput id="price-cached" type="number" min={0} value={cachedMicros} onChange={(e) => setCachedMicros(e.target.value)} />
                </Field>
                <Field label="Reasoning micros / 1M" htmlFor="price-reasoning">
                  <TextInput id="price-reasoning" type="number" min={0} value={reasoningMicros} onChange={(e) => setReasoningMicros(e.target.value)} />
                </Field>
              </div>
              <Button
                type="submit"
                variant="primary"
                size="sm"
                loading={createMutation.isPending}
                disabled={!engine.trim() || !model.trim()}
                icon={<Plus size={14} />}
              >
                Save price rule
              </Button>
            </form>
          </Card>
        )}

        {pricesQuery.error ? (
          <ErrorCard title="Could not load prices" error={pricesQuery.error} onRetry={() => void pricesQuery.refetch()} />
        ) : pricesQuery.isLoading ? (
          <SkeletonList rows={4} rowHeight={36} />
        ) : items.length === 0 ? (
          <EmptyState
            title="No model prices configured"
            description="Provider-reported costs still work; add price rules to compute costs when omitted."
          />
        ) : (
          <div className="g-table-wrap">
            <table className="g-table">
              <thead>
                <tr>
                  <th>Engine / Model</th>
                  <th className="is-num">In / 1M</th>
                  <th className="is-num">Out / 1M</th>
                  <th className="is-num">Cached / 1M</th>
                  <th>Effective</th>
                  <th />
                </tr>
              </thead>
              <tbody>
                {items.map((p) => (
                  <tr key={p.id}>
                    <td className="g-mono">
                      {p.engine} / {p.model}
                    </td>
                    <td className="is-num g-mono">{usdPer1M(p.input_micros_per_1m)}</td>
                    <td className="is-num g-mono">{usdPer1M(p.output_micros_per_1m)}</td>
                    <td className="is-num g-mono">{usdPer1M(p.cached_input_micros_per_1m)}</td>
                    <td className="g-muted">{new Date(p.effective_from).toLocaleDateString()}</td>
                    <td className="is-action">
                      {canEdit && (
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={deleteMutation.isPending}
                          onClick={() => deleteMutation.mutate(p.id)}
                          aria-label={`Delete price ${p.engine}/${p.model}`}
                        >
                          <Trash2 size={13} />
                        </Button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </Sheet>
  )
}
