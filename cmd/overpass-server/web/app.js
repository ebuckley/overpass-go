import {attributeList,preview,columnLabels,selectColumns} from './attributes.js'
import {createTabs} from './tabs.js'
import {createMap} from './map.js'

const $ = selector => document.querySelector(selector)
const make = (tag, text = '') => {
  const el = document.createElement(tag)
  el.textContent = text
  return el
}

const paths = {
  more:'M4 12h.1M12 12h.1M20 12h.1',
  rename:'M4 16L16 4l4 4L8 20H4z M13 7l4 4',
  book:'M12 6Q7 3 2 5v15q5-2 10 1 5-3 10-1V5q-5-2-10 1v15',
  link:'M10 13a5 5 0 0 0 7 0l4-4a5 5 0 0 0-7-7l-2 2 M14 11a5 5 0 0 0-7 0l-4 4a5 5 0 0 0 7 7l2-2',
  map:'M2 6l7-3 6 3 7-3v15l-7 3-6-3-7 3z M9 3v15m6-12v15',
  table:'M3 4h18v16H3z M3 9h18M3 14h18M10 9v11',
  code:'M8 6l-6 6 6 6m8-12 6 6-6 6M14 3l-4 18',
  fit:'M3 9V3h6m6 0h6v6m0 6v6h-6m-6 0H3v-6',
  plus:'M12 3v18M3 12h18',minus:'M3 12h18',
  down:'M6 9l6 6 6-6',left:'M15 5l-7 7 7 7',right:'M9 5l7 7-7 7',
  close:'M5 5l14 14M19 5 5 19',play:'M4 3l16 9-16 9z',
  download:'M12 2v13m-5-5 5 5 5-5M4 16v5h16v-5',
  search:'M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0zm-2 5 6 6',
  node:'M20 12a8 8 0 1 1-16 0 8 8 0 1 1 16 0zM13.5 12a1.5 1.5 0 1 1-3 0 1.5 1.5 0 1 1 3 0z',
  way:'M3 16h5v5H3zM16 3h5v5h-5zM8 16l8-8',
  relation:'M6 6h12l-6 13z M9 6a3 3 0 1 1-6 0 3 3 0 1 1 6 0zM21 6a3 3 0 1 1-6 0 3 3 0 1 1 6 0zM15 19a3 3 0 1 1-6 0 3 3 0 1 1 6 0z'
}
function icon(name) {
  const ns = 'http://www.w3.org/2000/svg'
  const svg = document.createElementNS(ns,'svg')
  const path = document.createElementNS(ns,'path')
  path.setAttribute('d',paths[name] || paths.code)
  svg.setAttribute('viewBox','0 0 24 24')
  svg.setAttribute('aria-hidden','true')
  svg.setAttribute('stroke','currentColor')
  svg.setAttribute('stroke-width',name === 'more' ? '3.5' : '1.8')
  svg.setAttribute('stroke-linecap','round')
  svg.setAttribute('stroke-linejoin','round')
  svg.setAttribute('fill',name === 'play' ? 'currentColor' : 'none')
  svg.append(path)
  return svg
}
document.querySelectorAll('[data-icon]').forEach(el => el.prepend(icon(el.dataset.icon)))

const token = '{{bbox}}'
const nearby = 'node('+token+')->.a;'
const defaultView = '-43.532,172.6362,16'
const overture = document.body.dataset.source === 'Overture'
const ways = nearby+'\nway(bn.a)'
const examples = [
  ...(overture ? [
    ['Overture coffee shops','node',nearby+'\nnode.a["overture:taxonomy"="coffee_shop"];'],
    ['Restaurants','node',nearby+'\nnode.a["overture:taxonomy"="restaurant"];'],
    ['Building outlines','way',ways+'["overture:type"="building"];'],
    ['Road segments','way',ways+'["overture:type"="segment"][highway];']
  ] : [
    ['Cafés in view','node',nearby+'\nnode.a["amenity"="cafe"];'],
    ['Parks and gardens','way',ways+'["leisure"~"park|garden"];'],
    ['A way and its nodes','way','way(4830781);\n(._;>;);']
  ]),
  ['Cycleways','way',ways+'["highway"="cycleway"];'],
  ['Bus routes','relation','rel["route"="bus"]\n  (around:800,-43.532,172.6362);',4]
].map(([name,type,selector,limit=100]) => ({name,type,ql:'[out:json];\n'+selector+'\nout geom '+limit+';'}))

$('dialog pre').textContent = examples[0].ql
$('#nameFilter').textContent = examples[0].ql.split('\n')[2].replace(';','[name~"Cafe|Coffee",i];')
for (const [button,example] of [['#try',examples[0]],['#tryWays',examples.find(e=>e.name==='Cycleways')]]) {
  $(button).onclick = () => {
    $('dialog').close()
    openQuery(example.ql)
  }
}

let query = $('#query')
const syntax = $('#syntax'), lines = $('#lines')
function paintQuery() {
  const tokens = query.value.split(/("[^"]*"|\b(?:node|way|rel|relation|nwr|out|around|geom|json)\b|-?\d+(?:\.\d+)?)/g)
  syntax.replaceChildren()
  tokens.forEach((text,i) => {
    if (!(i%2)) return syntax.append(text)
    const span = make('span',text)
    span.className = text.startsWith('"') ? 'str' : isNaN(text) ? 'kw' : 'num'
    syntax.append(span)
  })
  syntax.append('\n')
  lines.textContent = query.value.split('\n').map((_,i)=>i+1).join('\n')
  scrollEditor()
  live.disabled = !query.value.includes(token)
}
function scrollEditor() {
  syntax.scrollLeft = query.scrollLeft
  lines.scrollTop = syntax.scrollTop = query.scrollTop
}
let editing = false
function updateDraftStatus() {
  $('#stale').hidden = !doc || query.value === executed
}
function editQuery() {
  updateDraftStatus()
  $('#error').textContent = ''
  tabs.edit(query.value)
  clearTimeout(timer)
  waiting = false
  showLoading()
  paintQuery()
}
function editorKey(e) {
  if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
    e.preventDefault()
    if (!request) run(query.value)
  }
}
for (const {name,type,ql} of examples) {
  const button = make('button',name)
  button.prepend(icon(type))
  button.onclick = () => {
    $('#examples').hidePopover()
    openQuery(ql)
  }
  $('#examples').append(button)
}
$('#examples').onbeforetoggle = () => {
  const rect = $('#choose').getBoundingClientRect()
  $('#examples').style.left = Math.max(4,rect.right-218)+'px'
  $('#examples').style.top = Math.max(0,Math.min(innerHeight-265,rect.bottom))+'px'
}
$('#help').onclick = () => $('dialog').showModal()
$('dialog button').onclick = () => $('dialog').close()
if (/Mac|iPhone|iPad/.test(navigator.platform)) $('kbd').textContent = '⌘ ↵'

const list = $('#list'), data = $('#data'), search = $('#filters input'), type = $('#type')
const runButton = $('#run'), runLabel = [...runButton.childNodes]
const id = e => e.type+'/'+e.id
const title = e => e.tags?.name || e.tags?.ref || id(e)
let doc, elements = [], matches = [], selected = -1, request, executed, view, timer
const live = $('#live')
let waiting = false, loadingBase = false, queryBounds
function showLoading() {
  $('#copy').disabled = !doc || waiting || !!request
  $('#loading').textContent = waiting || request ? 'Loading results…' : (loadingBase && data.hidden) ? 'Loading map…' : ''
}
const map = createMap($('canvas'), i => {
  if (editing) showView('map')
  inspect(matches[i])
}, moved, busy => {
  loadingBase = busy
  showLoading()
})
function moved(resized = false) {
  if ($('#extent').matches(':popover-open')) $('#coordinates').textContent = map.bounds()
  if (resized) return
  if (!executed?.includes(token) || !live.checked || query.value !== executed) {
    clearTimeout(timer)
    timer = setTimeout(syncURL,200)
    return
  }
  clearTimeout(timer)
  request?.abort()
  if (!waiting) {
    waiting = true
    showLoading()
  }
  timer = setTimeout(() => run(executed, null, true),350)
}
live.onchange = () => {
  clearTimeout(timer)
  waiting = false
  showLoading()
  if (live.checked && query.value === executed) run(executed,null,true)
  else syncURL()
}
$('#extent').onbeforetoggle = () => {
  const rect = $('#bounds').getBoundingClientRect()
  $('#coordinates').textContent = map.bounds()
  $('#extent').style.left = Math.max(4,rect.right-310)+'px'
  $('#extent').style.top = Math.max(4,Math.min(innerHeight-245,rect.bottom))+'px'
}
$('#insert').onclick = () => {
  $('#extent').hidePopover()
  query.setRangeText(token,query.selectionStart,query.selectionEnd,'end')
  editQuery()
  query.focus()
}
$('#plus').onclick = () => map.zoom(1)
$('#minus').onclick = () => map.zoom(-1)
$('#fit').onclick = map.fit

function syncURL(push=false) {
  if (!push && !doc) return
  const params = new URLSearchParams({q:executed,view})
  if (selected >= 0) params.set('select',id(elements[selected]))
  if (matches.length || queryBounds) params.set('map',map.view())
  if (queryBounds) {
    params.set('bbox',queryBounds)
    if (!live.checked) params.set('live','0')
  }
  if (columns && view === 'table') params.set('columns',JSON.stringify([...columns]))
  if (search.value) params.set('filter',search.value)
  if (type.value) params.set('type',type.value)
  history[push ? 'pushState' : 'replaceState']({explorer:true},'','?'+params)
}
$('#copy').onclick = async () => {
  syncURL()
  try {
    await navigator.clipboard.writeText(location.href)
    $('#copy').replaceChildren(icon('link'),make('span','Copied'))
    setTimeout(()=>$('#copy').replaceChildren(icon('link'),make('span','Copy link')),1800)
  } catch {
    prompt('Copy visualization URL',location.href)
  }
}
$('#download').onclick = () => {
  const link = make('a')
  link.href = URL.createObjectURL(new Blob([JSON.stringify(doc,null,2)],{type:'application/json'}))
  link.download = 'overpass.json'
  link.click()
  setTimeout(()=>URL.revokeObjectURL(link.href),1000)
}

function inspect(index,focus=true) {
  data.querySelector('[aria-current]')?.removeAttribute('aria-current')
  data.querySelector('[data-index="'+index+'"]')?.setAttribute('aria-current','true')
  selected = index
  map.highlight(-1)
  map.select(matches.indexOf(index))
  $('#locate').hidden = !map.hasSelectionGeometry()
  $('#results').hidden = view === 'map' && index >= 0
  $('#detail').hidden = index < 0
  if (index < 0) return
  const element = elements[index], record = $('#record')
  record.replaceChildren(make('h2',title(element)),make('small',id(element)))
  function attributes(heading, values) {
    const dl = attributeList(Object.entries(values))
    if (dl.children.length) record.append(make('h3',heading),dl)
  }
  const {tags,nodes,members,geometry,...fields} = element
  attributes('Tags',tags || {})
  attributes('Attributes',fields)
  const refs = members || nodes?.map(ref=>({type:'node',ref}))
  if (refs?.length) {
    record.append(make('h3',(members ? 'Members' : 'Nodes')+' · '+refs.length))
    for (const {type,ref,role} of refs) {
      const key = type+'/'+ref
      const link = make('a',key+(role?' · '+role:''))
      const q = '[out:json];\n'+type+'('+ref+');\nout geom;'
      link.href = '?'+new URLSearchParams({q,select:key})
      record.append(link)
    }
  }
  $('#detail').scrollTop = 0
  if (focus) {
    $('#back').focus()
    syncURL()
  }
}
$('#locate').onclick = () => {
  showView('map')
  map.fitSelection()
  syncURL()
  $('canvas[tabindex]').focus()
}
$('#back').onclick = () => {
  const row = (view === 'table' ? data : list).querySelector('[data-index="'+selected+'"]')
  inspect(-1)
  syncURL()
  ;(row?.querySelector('button') || row || search).focus()
}

const picker = $('#picker'), findTag = $('#picker input')
let columns, tagKeys
picker.onbeforetoggle = event => {
  if (event.newState === 'closed') return
  populateChoices()
  const rect = $('#columns').getBoundingClientRect()
  picker.style.top = rect.bottom+6+'px'
  picker.style.right = Math.min(innerWidth-rect.right,Math.max(4,innerWidth-319))+'px'
  findTag.value = ''
  findTag.oninput()
}
findTag.oninput = () => {
  const term = findTag.value.trim().toLowerCase()
  for (const label of $('#choices').children) label.hidden = !label.textContent.toLowerCase().includes(term)
}

function setupColumns() {
  tagKeys = new Map()
  for (const e of elements) {
    for (const key of Object.keys(e.tags || {})) {
      if (key !== 'name') tagKeys.set(key,(tagKeys.get(key)||0)+1)
    }
  }
  tagKeys = new Map([...tagKeys].sort((a,b)=>b[1]-a[1] || a[0].localeCompare(b[0])))
  columns = selectColumns(tagKeys,columns)
}

function populateChoices() {
  const choices = $('#choices')
  choices.replaceChildren()
  for (const [key,count] of tagKeys) {
    const label = make('label'), box = make('input')
    box.type = 'checkbox'
    box.checked = columns.has(key)
    box.onchange = () => {
      if (box.checked) columns = new Set([key,...columns])
      else columns.delete(key)
      updateColumns()
    }
    box.value = key
    label.append(box,make('span',key),make('small',count))
    choices.append(label)
  }
}
$('#resetColumns').onclick = () => {
  columns = selectColumns(tagKeys)
  for (const box of document.querySelectorAll('#choices input')) box.checked = columns.has(box.value)
  updateColumns()
}

function updateColumns() {
  const {scrollTop,scrollLeft} = data
  renderView(data.querySelector('tbody').rows.length)
  data.scrollTop = scrollTop
  data.scrollLeft = scrollLeft
  syncURL()
}

function renderView(initialRows = 100) {
  const active = editing ? 'query' : view
  $('#queryPanel').dataset.viewMode = active
  $('#editor').hidden = !editing
  $('#results').hidden = active === 'map' && selected >= 0
  $('#copy').hidden = editing
  updateDraftStatus()
  if (active === 'table' && doc && !tagKeys) setupColumns()
  $('#columns').hidden = active !== 'table' || !doc || !tagKeys.size
  data.hidden = editing || view === 'map'
  showLoading()
  $('#controls').hidden = $('footer').hidden = !data.hidden
  document.querySelectorAll('[data-view]').forEach(button =>
    button.setAttribute('aria-pressed',button.dataset.view === active))
  data.replaceChildren()
  data.scrollLeft = 0
  if (data.hidden) return
  if (!doc) {
    data.append(make('p',request ? 'Running…' : 'Run the query to see results.'))
    return
  }
  if (view === 'json') {
    data.append(make('pre',JSON.stringify(doc,null,2)))
    return
  }
  const table = make('table'), head = table.createTHead().insertRow()
  const keys = [...columns]
  head.append(make('th','Element'))
  for (const [key,label] of columnLabels(keys)) {
    const th = make('th',label)
    th.title = key
    head.append(th)
  }
  table.setAttribute('aria-label','Query results')
  const body = table.createTBody()
  let offset = 0
  const more = make('button','Show more')
  function appendRows(limit = 100) {
    for (const i of matches.slice(offset,offset+limit)) {
      const e = elements[i], row = body.insertRow()
      row.dataset.index = i
      if (selected === i) row.setAttribute('aria-current','true')
      const button = make('button'), name = e.tags?.name
      button.append(make('span',name || id(e)))
      if (name) button.append(make('small',id(e)))
      button.title = name || id(e)
      // Keyboard activation of the element button also bubbles to the row.
      row.onclick = () => inspect(i)
      row.insertCell().append(button)
      for (const key of keys) {
        const cell = row.insertCell()
        if (!Object.hasOwn(e.tags || {},key)) {
          cell.append(make('small','—'))
          continue
        }
        const value = e.tags[key]
        cell.append(make('span',preview(key,value)))
        cell.title = value
      }
    }
    offset += limit
    more.hidden = offset >= matches.length
  }
  more.onclick = () => appendRows()
  data.append(table,more)
  appendRows(initialRows)
}
function showView(next) {
  editing = next === 'query'
  if (!editing) view = next
  renderView()
  if (editing) {
    query.focus({preventScroll:true})
    scrollEditor()
  } else syncURL()
}
document.querySelectorAll('[data-view]').forEach(button => {
  button.onclick = () => showView(button.dataset.view)
})

function filter(state) {
  const term = search.value.trim().toLowerCase()
  matches = []
  elements.forEach((e,i) => {
    if (type.value && e.type !== type.value) return
    if (term && !(id(e)+' '+JSON.stringify(e.tags)).toLowerCase().includes(term)) return
    matches.push(i)
  })
  map.setData(matches.map(i=>elements[i]),queryBounds ? 'keep' : state)
  const located = matches.some(i => {
    const e = elements[i]
    return e.lat != null || e.center || e.geometry || e.members?.some(m=>m.lat != null || m.geometry)
  })
  $('#notice').textContent = !matches.length ? 'No results' : located ? '' : 'No geometry. Try out geom;'
  $('#count').textContent = matches.length === elements.length ? elements.length : matches.length+' of '+elements.length
  list.replaceChildren()
  if (!matches.length) {
    let message = 'No results. Try a different area or tag.'
    if (elements.length) message = 'No matches. Try another filter.'
    else if (!overture && executed.includes('overture:')) {
      message = 'This server uses OpenStreetMap. Open this query on a server with an Overture database, or choose an OpenStreetMap example.'
    } else if (overture && executed.includes('amenity')) {
      message = 'This server uses Overture. Try the Overture coffee shops example to search by taxonomy.'
    }
    list.append(make('p',message))
  }
  let offset = 0
  const more = make('button','Show more')
  more.id = 'more'
  function appendRows() {
    more.remove()
    for (const i of matches.slice(offset,offset+100)) {
      const e = elements[i], row = make('button'), label = make('span',title(e))
      row.className = 'row'
      row.dataset.index = i
      label.append(make('small',e.type[0].toUpperCase()+e.type.slice(1)+' · '+e.id))
      row.append(icon(e.type),label,icon('right'))
      row.onclick = () => inspect(i)
      const marker = list.childElementCount
      row.onmouseenter = row.onfocus = () => map.highlight(marker)
      row.onmouseleave = row.onblur = () => map.highlight(-1)
      list.append(row)
    }
    offset += 100
    if (offset < matches.length) list.append(more)
  }
  more.onclick = appendRows
  appendRows()
  renderView()
}
search.oninput = type.onchange = () => {
  if (selected >= 0) inspect(-1)
  filter()
  syncURL()
}

// Shared links can replay the original rectangle on a different-sized screen.
// Only accept geographic coordinates for substitution into the query.
function savedBounds(value) {
  if (!value || !/^-?\d+(?:\.\d+)?(?:,-?\d+(?:\.\d+)?){3}$/.test(value)) return
  const [south,west,north,east] = value.split(',').map(Number)
  if (-90 <= south && south < north && north <= 90 && -180 <= west && west < east && east <= 180) return value
}

function resetResults(status) {
  search.disabled = type.disabled = true
  elements = matches = []
  doc = null
  inspect(-1)
  renderView()
  list.replaceChildren()
  $('#notice').textContent = ''
  $('#count').textContent = status
  $('#credit').textContent = $('#time').textContent = ''
  $('#download').disabled = true
}

function displayResults(time,camera) {
  elements = doc.elements || []
  $('#time').textContent = time
  $('#download').disabled = search.disabled = type.disabled = false
  const copyright = doc.osm3s?.copyright || ''
  if (overture && document.body.dataset.tiles === 'local' && /openstreetmap/i.test(copyright)) {
    const link = make('a','© OpenStreetMap contributors')
    link.href = 'https://www.openstreetmap.org/copyright'
    $('#credit').append(link)
  }
  if (copyright && !/overture|openstreetmap/i.test(copyright)) $('#credit').textContent = copyright
  tagKeys = null
  filter(camera)
}

function openQuery(ql,params) {
  tabs.open(ql,examples.find(e => e.ql === ql)?.name)
  run(ql,params)
}

async function run(ql, params, refresh = false) {
  clearTimeout(timer)
  request?.abort()
  const controller = new AbortController()
  request = controller
  waiting = false
  showLoading()
  const inView = ql.includes(token)
  if (params) live.checked = params.get('live') !== '0'
  const saved = savedBounds(params?.get('bbox'))
  if (inView) {
    if (params) map.setData([],params.get('map') || (saved && map.viewForBounds(saved)) || defaultView)
    else map.setData([],'keep')
  } else map.setData([],null)
  // A hidden map fills the data pane and has different dimensions.
  const previousArea = !params && !refresh && !data.hidden && queryBounds
  queryBounds = inView ? saved || previousArea || map.bounds() : null
  executed = ql
  if (!refresh) {
    if (params) view = ['table','json'].includes(params?.get('view')) ? params.get('view') : 'map'
    columns = null
    if (params?.has('columns')) {
      try {
        const keys = JSON.parse(params.get('columns'))
        if (Array.isArray(keys) && keys.every(k=>typeof k === 'string')) columns = new Set(keys)
      } catch {} // Ignore malformed column preferences in shared links.
    }
    search.value = params?.get('filter') || ''
    type.value = params?.get('type') || ''
  }
  $('#error').textContent = ''
  resetResults('Running…')
  runButton.textContent = 'Cancel'
  if (!params && !refresh) syncURL(true)
  const start = performance.now()
  try {
    if (!ql.trim()) throw Error('Enter a query or choose an example.')
    if (queryBounds) {
      const [south,west,north,east] = queryBounds.split(',').map(Number)
      if (live.checked && (north-south)*(east-west) > .02) {
        throw Error('Zoom in to resume live search, or turn off Search as map moves and run manually.')
      }
    }
    const expanded = inView ? ql.replaceAll(token,queryBounds) : ql
    const response = await fetch('/api/interpreter',{
      method:'POST', body:new URLSearchParams({data:expanded}), signal:controller.signal
    })
    const raw = await response.text()
    if (controller !== request) return
    if (!response.ok) {
      const body = new DOMParser().parseFromString(raw,'text/html').body
      const message = [...body.querySelectorAll('p')].map(p=>p.textContent).filter(p=>/error/i.test(p)).join('\n') || body.textContent
      throw Error(message.trim().slice(0,900) || response.statusText)
    }
    if (!raw.trimStart().startsWith('{')) throw Error('Start your query with [out:json]; to visualize the result.')
    doc = JSON.parse(raw)
    if (doc.remark) throw Error(doc.remark)
    if (!refresh && query.value === ql) editing = false
    displayResults(Math.round(performance.now()-start)+' ms',params?.get('map'))
    syncURL()
    const key = params?.get('select')
    if (key) {
      const i = elements.findIndex(e => id(e) === key)
      if (matches.includes(i)) inspect(i)
      else $('#notice').textContent = 'Selected element missing from results'
    }
  } catch (error) {
    if (controller !== request) return
    doc = null
    const canceled = controller.signal.aborted
    if (!refresh || !canceled) {
      editing = true
      $('#error').textContent = canceled ? 'Query canceled.' : error.message
      renderView()
    }
    $('#count').textContent = canceled ? 'Canceled' : 'Query failed'
    $('#notice').textContent = !canceled && inView ? (error.message.startsWith('Zoom in') ? 'Zoom in to resume live search' : 'Query failed') : ''
    list.append(make('p',canceled ? 'Query canceled.' : error.message))
  } finally {
    if (controller === request) {
      request = null
      showLoading()
      runButton.replaceChildren(...runLabel)
    }
  }
}
runButton.onclick = () => request ? request.abort() : run(query.value)

function switchTab(tab,previous,opening) {
  if (previous) {
    previous.editor = query
    previous.session = {
      doc,executed,queryBounds,view,editing,columns,selected,camera:map.view(),live:live.checked,
      term:search.value,type:type.value,time:$('#time').textContent
    }
  }
  clearTimeout(timer)
  request?.abort()
  request = null
  waiting = false
  runButton.replaceChildren(...runLabel)

  // Keep each textarea's native undo history and selection.
  const editor = tab.editor || query.cloneNode(false)
  if (!tab.editor) editor.value = tab.text
  query.replaceWith(editor)
  query = editor
  query.oninput = editQuery
  query.onscroll = scrollEditor
  query.onkeydown = editorKey
  paintQuery()

  const state = tab.session
  tab.session = null
  executed = state?.executed
  queryBounds = state?.queryBounds
  columns = state?.columns
  editing = !opening && (!state?.doc || state.editing)
  $('#error').textContent = ''
  view = state?.view || 'map'
  live.checked = state?.live ?? true
  search.value = state?.term || ''
  type.value = state?.type || ''
  resetResults('—')
  map.setData([],state?.camera || (previous ? 'keep' : defaultView))
  if (state?.doc && !opening) {
    doc = state.doc
    displayResults(state.time,state.camera)
    if (state.selected >= 0) inspect(state.selected,false)
    syncURL()
  } else {
    executed = queryBounds = null
    list.append(make('p','Run the query to see results.'))
    if (!opening) history.replaceState({explorer:true},'',location.pathname)
  }
  showLoading()
}

const tabs = createTabs(switchTab)
function openLocation() {
  const params = new URLSearchParams(location.search)
  openQuery(params.get('q') ?? examples[0].ql,params)
}
window.onpopstate = openLocation
// A fresh shared link replays its query. Reloading our own history entry
// restores the active draft, which may differ from the last query run.
const shared = !history.state?.explorer && new URLSearchParams(location.search).has('q')
if (shared || !tabs.restore()) {
  history.replaceState({explorer:true},'',location.href)
  openLocation()
}
