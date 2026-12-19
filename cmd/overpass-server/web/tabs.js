const $ = selector => document.querySelector(selector)
const storageKey = 'overpass.queries.v1.' + document.body.dataset.source

function load() {
  try {
    const {tabs, active} = JSON.parse(localStorage.getItem(storageKey))
    if (Array.isArray(tabs) && Number.isInteger(active) && tabs[active] &&
        tabs.every(t => typeof t.name === 'string' && t.name.trim() && typeof t.text === 'string')) {
      return {tabs:tabs.map(({name,text}) => ({name,text})), active}
    }
  } catch {
    // Storage may be disabled or contain invalid JSON.
  }
}

export function createTabs(onSwitch) {
  const saved = load()
  const tabs = saved?.tabs || []
  const strip = $('#tabs')
  let current

  function save() {
    try {
      localStorage.setItem(storageKey,JSON.stringify({
        active:tabs.indexOf(current),
        tabs:tabs.map(({name,text}) => ({name,text}))
      }))
      $('#saveWarning').hidden = true
    } catch {
      $('#saveWarning').hidden = false
    }
  }

  function render(focus) {
    strip.replaceChildren()
    for (const [index,tab] of tabs.entries()) {
      const button = document.createElement('button')
      button.id = 'tab-'+index
      button.textContent = button.title = tab.name
      button.setAttribute('role','tab')
      button.setAttribute('aria-controls','queryPanel')
      button.setAttribute('aria-selected',tab === current)
      button.tabIndex = tab === current ? 0 : -1
      button.onclick = () => activate(tab,'focus')
      button.onkeydown = event => {
        const targets = {ArrowLeft:(index+tabs.length-1)%tabs.length,
          ArrowRight:(index+1)%tabs.length, Home:0, End:tabs.length-1}
        if (Object.hasOwn(targets,event.key)) {
          event.preventDefault()
          activate(tabs[targets[event.key]],'focus')
        } else if (event.key === 'F2') rename()
        else if (event.key === 'Delete') close()
      }
      strip.append(button)
    }
    const selected = strip.children[tabs.indexOf(current)]
    $('#queryPanel').setAttribute('aria-labelledby',selected.id)
    if (focus) selected.focus({preventScroll:true})
    if (selected.offsetLeft < strip.scrollLeft ||
        selected.offsetLeft+selected.offsetWidth > strip.scrollLeft+strip.clientWidth) {
      strip.scrollLeft = selected.offsetLeft
    }
  }

  function activate(tab,mode) {
    if (current === tab) return
    const previous = current
    current = tab
    render(mode === 'focus')
    onSwitch(tab,previous,mode === 'open')
    save()
  }

  function add(text='',name,mode) {
    let i = 1
    while (tabs.some(t => t.name === 'Query '+i)) i++
    const tab = {name:name || 'Query '+i,text}
    tabs.push(tab)
    activate(tab,mode)
  }

  function close() {
    if (current.text.trim() && !confirm('Delete “'+current.name+'” from this browser?')) return
    const index = tabs.indexOf(current)
    tabs.splice(index,1)
    if (tabs.length) activate(tabs[index] || tabs.at(-1),'focus')
    else newQuery()
  }

  function newQuery() {
    add()
    $('#query').focus()
  }

  function rename() {
    const name = prompt('Query name',current.name)?.trim()
    if (!name) return
    current.name = name
    render(true)
    save()
  }

  $('#options').onclick = event => {
    if (event.target.closest('button')) $('#options').hidePopover()
  }
  $('#duplicate').onclick = () => {
    add(current.text,current.name+' copy')
    $('#query').focus()
  }
  $('#newQuery').onclick = newQuery
  $('#closeQuery').onclick = close
  $('#rename').onclick = rename
  strip.ondblclick = event => {
    if (event.target.matches('[role=tab]')) rename()
  }
  return {
    restore() {
      if (!saved) return false
      activate(tabs[saved.active])
      return true
    },
    open(text,name) {
      const match = tabs.find(tab => tab.text === text)
      if (match) activate(match,'open')
      else add(text,name,'open')
    },
    edit(text) {
      current.text = text
      save()
    }
  }
}
