// Only request visible XYZ tiles. The browser handles HTTP caching. Keep a
// small decoded working set as well, so a recent view can be drawn immediately.
export function createTiles(canvas, source, onLoading, offline) {
  const ctx = canvas.getContext('2d', {alpha:false})
  const cache = new Map()
  let visible = [], pending = 0, frame, delay, busy = false, stopped = false
  let camera

  function loading(value) {
    if (busy === value) return
    busy = value
    onLoading(value)
  }

  function schedule() {
    if (!frame && !stopped) frame = requestAnimationFrame(paint)
  }

  function draw(tile) {
    const {x,y,scale} = camera
    const size = scale / 2**tile.z
    const left = tile.col*size - x*scale + canvas.width/2
    const top = tile.row*size - y*scale + canvas.height/2
    if (left >= canvas.width || top >= canvas.height || left+size <= 0 || top+size <= 0) return
    // Round shared edges in device pixels to avoid seams at fractional zoom.
    ctx.drawImage(tile.image, Math.round(left), Math.round(top),
      Math.round(left+size)-Math.round(left), Math.round(top+size)-Math.round(top))
  }

  function paint() {
    frame = null
    const {x,y,z,scale} = camera
    const count = 2**z
    const dx = canvas.width/scale/2, dy = canvas.height/scale/2
    visible = []
    for (let row=Math.max(0,Math.floor((y-dy)*count)); row<Math.min(count,(y+dy)*count); row++) {
      for (let col=Math.max(0,Math.floor((x-dx)*count)); col<Math.min(count,(x+dx)*count); col++) {
        const key = z+'/'+col+'/'+row
        const tile = cache.get(key) || {key,z,col,row}
        if (tile.failed && Date.now() >= tile.retryAt) tile.failed = false
        cache.delete(key)
        cache.set(key,tile)
        visible.push(tile)
      }
    }
    // While zooming, keep previously drawn imagery underneath missing tiles.
    ctx.fillStyle = '#efeeea'
    ctx.fillRect(0,0,canvas.width,canvas.height)
    if (visible.some(t=>!t.ready)) {
      const previous = [...cache.values()].filter(t=>t.ready && t.z !== z)
      previous.sort((a,b)=>Math.abs(b.z-z)-Math.abs(a.z-z)).forEach(draw)
    }
    for (const tile of visible) if (tile.ready) draw(tile)
    for (const [key,tile] of cache) {
      if (cache.size <= Math.max(96,visible.length+pending)) break
      if (!tile.loading) cache.delete(key)
    }
    if (!delay) pump()
  }

  function pump() {
    if (stopped || delay) return
    const todo = visible.filter(t=>!t.ready && !t.loading && !t.failed)
    const {x,y,z} = camera
    const distance = t => Math.hypot(t.col+.5-x*2**z, t.row+.5-y*2**z)
    todo.sort((a,b)=>distance(a)-distance(b))
    for (const tile of todo) {
      if (pending >= 6) break
      pending++
      tile.loading = true
      const image = new Image()
      image.decoding = 'async'
      image.referrerPolicy = 'strict-origin'
      image.onload = image.onerror = () => {
        pending--
        tile.loading = false
        tile.ready = !!image.naturalWidth
        tile.failed = !tile.ready
        if (tile.failed) tile.retryAt = Date.now()+60000
        schedule()
      }
      tile.image = image
      image.src = source+'/'+tile.key+'.png'
    }
    loading(visible.some(t=>!t.ready && !t.failed))
    if (visible.length && visible.every(t=>t.failed)) {
      stopped = true
      offline()
    }
  }

  return function update(x,y,zoom,dpr) {
    // Favor slightly larger labels and fewer images between integer levels.
    const z = Math.min(19,Math.floor(zoom+.25))
    // Coalesce intermediate wheel zoom levels without delaying cached draws.
    if (camera && camera.z !== z) {
      clearTimeout(delay)
      delay = setTimeout(() => { delay = null; schedule() },100)
    }
    camera = {x,y,z,scale:256*2**zoom*dpr}
    schedule()
  }
}
