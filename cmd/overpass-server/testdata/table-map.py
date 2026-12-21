# Run with factory-ui table-map --fixture sample --script cmd/overpass-server/testdata/table-map.py
from urllib.parse import parse_qs, urlparse

row = page.locator('#data tbody button').first
row.focus()
page.keyboard.press('Enter')
assert page.locator('#back:focus').count()
selection = parse_qs(urlparse(page.url).query)['select']
page.keyboard.press('Tab')
assert page.locator('#locate:focus').count()
snap('details')
page.keyboard.press('Enter')
assert page.locator('canvas:focus').count()
params = parse_qs(urlparse(page.url).query)
assert params['view'] == ['map'] and params['select'] == selection
assert page.evaluate("document.documentElement.scrollWidth <= innerWidth")

# The selected point has a dark center, distinct from ordinary blue markers.
page.wait_for_function("""() => {
    const canvas = document.querySelector('canvas[tabindex]')
    const pixel = canvas.getContext('2d').getImageData(canvas.width/2,canvas.height/2,1,1).data
    return pixel[3] === 255 && pixel[2] > 80 && pixel[2] < 160
}""")
snap('mapped')
page.keyboard.press('ArrowRight')
page.locator('[data-view=table]').click()
assert page.locator('tr[aria-current]').count() == 1
page.locator('#back').press('Enter')
assert page.locator('#data button:focus').count()
