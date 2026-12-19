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

export function appendTags(cell,tags) {
  const entries = Object.entries(tags || {})
  if (!entries.length) return
  const limit = 3
  cell.append(attributeList(entries.slice(0,limit)))
  const remaining = entries.length - limit
  if (remaining <= 0) return
  const details = document.createElement('details'), summary = document.createElement('summary')
  summary.textContent = remaining + ' more ' + (remaining === 1 ? 'tag' : 'tags')
  details.append(summary,attributeList(entries.slice(limit)))
  cell.append(details)
}
