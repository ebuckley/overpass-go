import {createTiles} from './tiles.js'

// Normalized Web Mercator coordinates. One world is 256 CSS pixels at zoom 0.
const rad = Math.PI / 180
const clamp = (v, min, max) => Math.max(min, Math.min(max, v))
const latitude = y => Math.atan(Math.sinh((1 - 2 * y) * Math.PI)) / rad
const longitude = x => x * 360 - 180
const project = p => p && Number.isFinite(p.lon) && Number.isFinite(p.lat) ?
  [p.lon / 360 + .5, .5 - Math.asinh(Math.tan(clamp(p.lat, -85.051129, 85.051129) * rad)) / (2 * Math.PI)] : null

function shapes(element, nodes) {
  const parts = []
  for (const member of element.members || [element]) {
    const line = member.geometry?.map(project) || member.nodes?.map(id => nodes.get(id))
    if (line?.some(Boolean)) {
      // Split at missing vertices so isolated coordinates still draw as points.
      let start = 0
      for (let i = 0; i <= line.length; i++) {
        if (line[i]) continue
        if (i > start) parts.push(start === 0 && i === line.length ? line : line.slice(start,i))
        start = i + 1
      }
    }
    else {
      const p = project(member) || project(member.center) || (member.type === 'node' && nodes.get(member.ref))
      if (p) parts.push([p])
    }
  }
  if (!parts.length && project(element.center)) parts.push([project(element.center)])
  return parts
}

function extent(parts) {
  let left = Infinity, top = Infinity, right = -Infinity, bottom = -Infinity
  for (const line of parts) for (const p of line) {
    if (!p) continue
    left = Math.min(left, p[0])
    right = Math.max(right, p[0])
    top = Math.min(top, p[1])
    bottom = Math.max(bottom, p[1])
  }
  return {left, top, right, bottom}
}

const blue = '#0069ed'
const land = '#efeeea'

function paintStreets(ctx, ways, pixel, width, height, zoom) {
  const major = new Path2D(), minor = new Path2D(), paths = new Path2D()
  const labels = []
  const factor = clamp(2 ** (zoom - 15.6), .6, 2.8)
  ctx.lineJoin = ctx.lineCap = 'round'
  function stroke(path, color, size) {
    ctx.strokeStyle = color
    ctx.lineWidth = size
    ctx.stroke(path)
  }

  for (const {tags, geometry} of ways) {
    if (!geometry || !tags) continue
    const {highway, waterway, natural, building, name} = tags
    const points = geometry.map(project).filter(Boolean).map(pixel)
    if (points.length < 2) continue
    const path = new Path2D()
    for (const [x,y] of points) path.lineTo(x,y)
    if (highway) {
      const main = /^(motorway|trunk|primary|secondary|tertiary)/.test(highway)
      const small = /^(footway|path|service|cycleway)$/.test(highway)
      const layer = small ? paths : main ? major : minor
      layer.addPath(path)
      if (!small && name) {
        const [x,y] = points[0], [u,v] = points.at(-1)
        const length = Math.hypot(x-u, y-v)
        if (length > 40) labels.push({x:(x+u)/2, y:(y+v)/2, name, angle:Math.atan((v-y)/(u-x)), priority:length + (main ? 60 : 0)})
      }
    } else if (waterway === 'river' || waterway === 'stream') {
      stroke(path, '#a9d3eb', factor * (waterway === 'river' ? 13 : 3))
    } else if (building || natural === 'water' || natural === 'wood' ||
               tags.landuse === 'grass' || ['park','garden'].includes(tags.leisure)) {
      ctx.fillStyle = natural === 'water' ? '#a9d3eb' : building ? '#dfded9' : '#cde3c6'
      ctx.fill(path)
      if (name && tags.leisure === 'park') {
        const {left,top,right,bottom} = extent([points])
        if (right-left > 60) labels.push({x:(left+right)/2, y:(top+bottom)/2, name, angle:0, park:true, priority:500})
      }
    }
  }
  stroke(paths, '#ffffffbd', 2 * factor)
  stroke(minor, '#ddddd8', 8 * factor + 1.5)
  stroke(major, '#d8d8d4', 12 * factor + 1.5)
  stroke(minor, '#fff', 8 * factor)
  stroke(major, '#fff', 12 * factor)

  ctx.font = '500 11px system-ui, sans-serif'
  ctx.textAlign = 'center'
  ctx.textBaseline = 'middle'
  const used = []
  for (const {x,y,name,angle,park} of labels.sort((a,b) => b.priority-a.priority)) {
    if (x < 0 || y < 0 || x > width || y > height) continue
    const size = ctx.measureText(name).width/2
    const w = size*Math.abs(Math.cos(angle))+13, h = size*Math.abs(Math.sin(angle))+12
    if (used.some(p => (Math.abs(x-p.x)<w+p.w && Math.abs(y-p.y)<h+p.h) ||
      (p.name === name && Math.hypot(x-p.x,y-p.y)<400))) continue
    used.push({x,y,w,h,name})
    ctx.save()
    ctx.translate(x,y)
    ctx.rotate(angle)
    ctx.strokeStyle = park ? '#e2f0d9' : '#ffffffee'
    ctx.fillStyle = park ? '#42673f' : '#737679'
    ctx.lineWidth = 3
    ctx.strokeText(name,0,0)
    ctx.fillText(name,0,0)
    ctx.restore()
  }
}

export function createMap(canvas, onSelect, onMove, onLoading) {
  const ctx = canvas.getContext('2d')
  const backdrop = document.createElement('canvas')
  backdrop.id = 'basemap'
  backdrop.setAttribute('aria-hidden','true')
  canvas.after(backdrop)
  const source = document.body.dataset.tiles
  let tiles = source && source !== 'local' && createTiles(backdrop,source,onLoading,() => {
    tiles = null
    update()
  })
  let width = 0, height = 0, dpr = 1
  let x = .5, y = .5, zoom = 1, auto = true
  let data = [], shapesByIndex = [], selected = -1, hovered = -1
  let streets = [], area, timer, request, frame
  const scale = () => 256 * 2 ** zoom
  const pixel = ([u,v]) => [(u-x)*scale()+width/2, (v-y)*scale()+height/2]
  const view = () => [latitude(y).toFixed(7),longitude(x).toFixed(7),zoom.toFixed(3)].join(',')

  function bounds(dx = canvas.clientWidth/scale()/2, dy = canvas.clientHeight/scale()/2) {
    return [latitude(Math.min(1,y+dy)),longitude(Math.max(0,x-dx)),
      latitude(Math.max(0,y-dy)),longitude(Math.min(1,x+dx))].map(v => v.toFixed(7)).join(',')
  }

  function paintBase() {
    const base = backdrop.getContext('2d')
    base.setTransform(dpr,0,0,dpr,0,0)
    base.fillStyle = land
    base.fillRect(0,0,width,height)
    paintStreets(base, streets, pixel, width, height, zoom)
    redraw()
  }

  // Local, optional context only. Limit both geographic scope and result size.
  // Looking up parent ways of nodes avoids an extract-wide way scan.
  async function loadBase() {
    const dx = width/scale()/2, dy = height/scale()/2
    if (!width || !height || dx*dy > 5e-9 || zoom < 13) return
    const detail = zoom >= 16.5
    if (area && area.detail === detail && Math.abs(x-area.x)+dx <= area.dx &&
        Math.abs(y-area.y)+dy <= area.dy) return
    const box = {x,y,dx:dx*1.2,dy:dy*1.2,detail}
    const bbox = bounds(box.dx,box.dy)
    const roads = 'motorway|trunk|primary|secondary|tertiary|residential|unclassified|pedestrian|living_street'
    const extra = detail ? '|service|footway|cycleway|path' : ''
    const filter = '[~"^(highway|natural|waterway|leisure|landuse)$"~"^('+roads+extra+'|park|garden|grass|wood|river|stream|water)$"]'
    const ways = detail ? '(way(bn.a)'+filter+';way(bn.a)[building];);' : 'way(bn.a)'+filter+';'
    const ql = '[out:json][timeout:6];node('+bbox+')->.a;'+ways+'out geom 5000;'
    const controller = new AbortController()
    request = controller
    onLoading(true)
    try {
      const response = await fetch('/api/interpreter', {
        method:'POST', body:new URLSearchParams({data:ql}), signal:request.signal
      })
      if (!response.ok) return
      const result = await response.json()
      if (!result.remark) {
        streets = result.elements
        area = box
        paintBase()
      }
    } catch (error) {
      if (error.name !== 'AbortError') console.warn('Map background unavailable',error)
    } finally {
      if (request === controller) {
        request = null
        onLoading(false)
      }
    }
  }

  function update() {
    x = clamp(x,0,1)
    y = clamp(y,0,1)
    redraw()
    if (tiles) {
      if (width && height) tiles(x,y,zoom,dpr)
      return
    }
    if (zoom < 13 && streets.length) {
      streets = []
      area = null
    }
    request?.abort()
    clearTimeout(timer)
    timer = setTimeout(loadBase,180)
    paintBase()
  }

  // Rasterize each marker style once per display density, including its shadow.
  const markers = new Map()
  function marker(active) {
    if (markers.has(active)) return markers.get(active)
    const image = document.createElement('canvas')
    image.width = image.height = Math.ceil(40*dpr)
    const brush = image.getContext('2d')
    brush.scale(dpr,dpr)
    if (active) {
      brush.beginPath()
      brush.arc(20,20,16,0,2*Math.PI)
      if (active === 'selected') {
        brush.strokeStyle = 'white'
        brush.lineWidth = 7
        brush.stroke()
      }
      brush.fillStyle = '#0069ed22'
      brush.strokeStyle = blue
      brush.lineWidth = active === 'selected' ? 3 : 1.5
      brush.fill()
      brush.stroke()
    }
    brush.beginPath()
    brush.arc(20,20,active ? 8 : 6,0,2*Math.PI)
    brush.fillStyle = active === 'selected' ? '#003979' : blue
    brush.strokeStyle = 'white'
    brush.lineWidth = 2
    brush.shadowColor = '#09254a66'
    brush.shadowBlur = 4*dpr
    brush.shadowOffsetY = dpr
    brush.fill()
    brush.shadowColor = 'transparent'
    brush.stroke()
    markers.set(active,image)
    return image
  }

  function drawFeature(i, active) {
    const parts = shapesByIndex[i]
    if (!parts) return
    ctx.strokeStyle = blue
    ctx.fillStyle = '#0069ed22'
    ctx.lineWidth = active ? 6 : 3
    ctx.lineJoin = ctx.lineCap = 'round'
    for (const line of parts) {
      if (line.length === 1 && line[0]) {
        const [u,v] = pixel(line[0])
        if (u < -20 || v < -20 || u > width+20 || v > height+20) continue
        ctx.drawImage(marker(active),u-20,v-20,40,40)
      } else {
        ctx.beginPath()
        let pen = false
        for (const p of line) {
          if (p) pen ? ctx.lineTo(...pixel(p)) : ctx.moveTo(...pixel(p))
          pen = !!p
        }
        if (line[0] && line.at(-1) && line[0][0] === line.at(-1)[0] && line[0][1] === line.at(-1)[1]) ctx.fill()
        if (active === 'selected') {
          ctx.strokeStyle = 'white'
          ctx.lineWidth = 10
          ctx.stroke()
          ctx.strokeStyle = '#003979'
          ctx.lineWidth = 6
        }
        ctx.stroke()
      }
    }
  }

  function redraw() {
    if (frame || !width || !height) return
    frame = requestAnimationFrame(() => {
      frame = null
      if (!width || !height) return
      ctx.setTransform(dpr,0,0,dpr,0,0)
      ctx.clearRect(0,0,width,height)
      shapesByIndex.forEach((_,i) => drawFeature(i,false))
      if (hovered !== selected) drawFeature(hovered,true)
      drawFeature(selected,'selected')
      const meters = 40075016.7*Math.cos(latitude(y)*rad)/scale()
      const unit = 10 ** Math.floor(Math.log10(meters*100))
      const distance = unit * [5,2,1].find(n => n*unit <= meters*100)
      ctx.fillStyle = '#374149'
      ctx.fillRect(16,height-17,distance/meters,2)
      ctx.font = '500 11px system-ui'
      const label = distance >= 1000 ? distance/1000+' km' : distance+' m'
      ctx.strokeStyle = 'white'
      ctx.lineWidth = 3
      ctx.strokeText(label,16,height-22)
      ctx.fillText(label,16,height-22)
    })
  }

  function fit(parts) {
    auto = !parts
    const {left,top,right,bottom} = extent(parts || shapesByIndex.flat())
    if (Number.isFinite(left)) {
      x = (left+right)/2
      y = (top+bottom)/2
      // Read the new layout immediately after leaving Table, before ResizeObserver runs.
      const w = canvas.clientWidth, h = canvas.clientHeight
      const available = parts ? Math.max(w - 128,w * .5) : w * .78
      const pixels = Math.min(available/(right-left),h * .78/(bottom-top))
      zoom = clamp(Math.log2(pixels / 256),0,17)
    }
    update()
  }
  function move(delta, u=width/2, v=height/2, panX=0, panY=0) {
    auto = false
    const old = scale()
    zoom = clamp(zoom+delta,0,21)
    x += (u-width/2)*(1/old-1/scale()) - panX/old
    y += (v-height/2)*(1/old-1/scale()) - panY/old
    update()
    onMove()
  }

  new ResizeObserver(() => {
    const resized = width && height && (width !== canvas.clientWidth || height !== canvas.clientHeight)
    width = canvas.clientWidth
    height = canvas.clientHeight
    markers.clear()
    dpr = Math.min(devicePixelRatio,2)
    canvas.width = backdrop.width = width*dpr
    canvas.height = backdrop.height = height*dpr
    if (auto) fit()
    else update()
    if (resized) onMove(true)
  }).observe(canvas)

  function hit(u,v) {
    let best = 11, found = -1
    shapesByIndex.forEach((parts,i) => {
      for (const line of parts) {
        let prev
        for (const p of line) {
          if (!p) { prev = null; continue }
          const [a,b] = pixel(p)
          const dx = prev ? prev[0]-a : 0, dy = prev ? prev[1]-b : 0
          const t = clamp(((u-a)*dx+(v-b)*dy)/(dx*dx+dy*dy || 1),0,1)
          const distance = Math.hypot(u-a-t*dx,v-b-t*dy)
          if (distance < best) { best = distance; found = i }
          prev = [a,b]
        }
      }
    })
    return found
  }

  const pointers = new Map()
  let down
  canvas.style.touchAction = 'none'
  canvas.onpointerdown = e => {
    if (e.button !== 0) return
    canvas.setPointerCapture(e.pointerId)
    pointers.set(e.pointerId,e)
    down = pointers.size === 1 ? e : null
  }
  canvas.onpointermove = e => {
    const last = pointers.get(e.pointerId)
    if (!last) {
      const next = hit(e.offsetX,e.offsetY)
      if (next === hovered) return
      hovered = next
      canvas.style.cursor = hovered >= 0 ? 'pointer' : 'grab'
      const item = data[hovered]
      canvas.title = item ? item.tags?.name || item.type+' '+item.id : ''
      redraw()
      return
    }
    if (down && Math.hypot(e.clientX-down.clientX,e.clientY-down.clientY)<4) return
    down = null
    hovered = -1
    canvas.style.cursor = 'grabbing'
    pointers.set(e.pointerId,e)
    const other = [...pointers.values()].find(p => p !== e)
    if (other) {
      const distance = p => Math.max(1,Math.hypot(p.clientX-other.clientX,p.clientY-other.clientY))
      move(Math.log2(distance(e)/distance(last)),other.offsetX,other.offsetY)
    } else move(0,0,0,e.clientX-last.clientX,e.clientY-last.clientY)
  }
  canvas.onpointerup = e => {
    if (down) {
      const i = hit(e.offsetX,e.offsetY)
      if (i !== -1) onSelect(i)
    }
    down = null
    canvas.style.cursor = 'grab'
    pointers.delete(e.pointerId)
  }
  canvas.onpointercancel = e => { pointers.delete(e.pointerId); down = null }
  canvas.onpointerleave = () => { hovered = -1; redraw() }
  canvas.onwheel = e => {
    e.preventDefault()
    move(clamp(-e.deltaY*(e.deltaMode ? .25 : .005),-1,1),e.offsetX,e.offsetY)
  }
  canvas.onkeydown = e => {
    const dir = {ArrowUp:[0,80], ArrowDown:[0,-80], ArrowLeft:[80,0], ArrowRight:[-80,0]}[e.key]
    if (dir) move(0,0,0,...dir)
    else if (e.key === '+' || e.key === '=') move(1)
    else if (e.key === '-') move(-1)
    else return
    e.preventDefault()
  }

  return {
    bounds,
    viewForBounds(box) {
      const [south,west,north,east] = box.split(',').map(Number)
      const [left,bottom] = project({lat:south,lon:west})
      const [right,top] = project({lat:north,lon:east})
      const pixels = Math.min(canvas.clientWidth/(right-left),canvas.clientHeight/(bottom-top))
      return [latitude((top+bottom)/2),longitude((left+right)/2),clamp(Math.log2(pixels/256),0,21)].join(',')
    },
    setData(elements, state) {
      data = elements
      selected = hovered = -1
      const nodes = new Map(elements.filter(e => e.type === 'node').map(e => [e.id,project(e)]))
      shapesByIndex = elements.map(e => shapes(e,nodes))
      // A viewport query owns its camera, even when the result is empty.
      if (state === 'keep') {
        auto = false
        redraw()
        return
      }
      const [lat,lon,z] = state?.split(',').map(Number) || []
      if (Math.abs(lat)<=90 && Math.abs(lon)<=180 && z>=0 && z<=21) {
        auto = false
        ;[x,y] = project({lat,lon})
        zoom = z
        update()
      } else fit()
    },
    hasSelectionGeometry() { return !!shapesByIndex[selected]?.length },
    fitSelection() {
      if (shapesByIndex[selected]?.length) fit(shapesByIndex[selected])
    },
    select(i) { selected = i; redraw() },
    highlight(i) { hovered = i; redraw() },
    zoom: delta => move(delta),
    fit() { fit(); onMove() },
    view
  }
}
