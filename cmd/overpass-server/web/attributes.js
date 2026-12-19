export function attributeList(entries) {
  const list = document.createElement('dl')
  for (const [key,value] of entries) {
    const term = document.createElement('dt'), description = document.createElement('dd')
    term.textContent = key
    description.textContent = typeof value === 'object' ? JSON.stringify(value) : value
    list.append(term,description)
  }
  return list
}

export function selectColumns(tagKeys,saved) {
  if (saved) {
    const available = new Set([...saved].filter(key=>tagKeys.has(key)))
    if (!saved.size || available.size) return available
  }
  const preferred = ['overture:addresses','overture:phones','overture:websites','overture:taxonomy',
    'amenity','shop','tourism','highway','ref','addr:street','phone','website']
  const ordered = new Set([...preferred.filter(key=>tagKeys.has(key)),...tagKeys.keys()])
  return new Set([...ordered].slice(0,3))
}

export function columnLabels(keys) {
  const labels = keys.map(key => {
    if (!key.startsWith('overture:')) return key
    const name = key.slice(9).replaceAll('_',' ')
    return name.charAt(0).toUpperCase()+name.slice(1)
  })
  const seen = new Set(['element'])
  const duplicate = new Set()
  for (const label of labels) {
    const lower = label.toLowerCase()
    if (seen.has(lower)) duplicate.add(lower)
    seen.add(lower)
  }
  return keys.map((key,i)=>[key,duplicate.has(labels[i].toLowerCase()) ? key : labels[i]])
}

// Overture encodes structured properties as JSON strings. Keep the raw tags intact for inspection.
export function preview(key,value) {
  if (!key.startsWith('overture:') || typeof value !== 'string' || !/^[\[{]/.test(value)) return value
  try {
    const parsed = JSON.parse(value)
    if (Array.isArray(parsed)) {
      if (parsed.every(item=>typeof item === 'string')) return parsed.filter(Boolean).join(', ') || value
      if (key === 'overture:addresses') return parsed.map(a=>a.freeform || a.locality).filter(Boolean).join(', ') || value
      if (key === 'overture:sources') return parsed.map(s=>s.dataset).filter(Boolean).join(', ') || value
    }
    return parsed.primary || parsed.names?.primary || value
  } catch {
    return value
  }
}
