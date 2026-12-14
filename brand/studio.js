const $ = selector => document.querySelector(selector)
const svgURL = svg => 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(svg)

const sets = [...document.querySelectorAll('#sets button')]
const choices = [0, prints.length]
const all = prints.concat(designs)
sets.forEach((button, i) => button.onclick = () => tabs[choices[i]].click())

const tabs = all.map((d, i) => {
  const button = document.createElement('button')
  button.id = d.id
  button.setAttribute('role','tab')
  button.setAttribute('aria-controls','board')
  button.innerHTML = mark(d, 'currentColor') + d.name
  button.onclick = () => {
    show(i)
    history.replaceState(null, '', '#' + d.id)
  }
  $('#tabs').append(button)
  return button
})

$('#tabs').onkeydown = event => {
  const visible = tabs.filter(tab => !tab.hidden)
  const i = visible.indexOf(event.target)
  const n = visible.length
  const next = {ArrowRight:(i+1)%n, ArrowLeft:(i+n-1)%n, Home:0, End:n-1}[event.key]
  if (next === undefined) return
  event.preventDefault()
  visible[next].focus()
  visible[next].click()
}

function show(i) {
  const d = all[i]
  const set = Number(i >= prints.length)
  choices[set] = i
  sets.forEach((button,j) => button.setAttribute('aria-pressed', set === j))
  document.body.classList.toggle('print',set === 0)
  $('#badge').innerHTML = mark(d,'currentColor',32)
  const number = String(i + 1 - set * prints.length).padStart(2,'0')
  const [black,accent,white] = d.colors
  const filename = 'fuzztape-linux-' + d.id
  tabs.forEach((tab,j) => {
    tab.hidden = (j < prints.length) !== (set === 0)
    tab.tabIndex = i === j ? 0 : -1
    tab.setAttribute('aria-selected', i === j)
  })
  const board = $('#board')
  board.setAttribute('aria-labelledby',d.id)
  board.style.setProperty('--black',black)
  board.style.setProperty('--white',white)
  board.style.setProperty('--accent',accent)
  board.style.setProperty('--on',d.colors[d.on])
  $('#plate').textContent = number+' / '+d.title
  $('#story').textContent = d.story
  $('#number').textContent = number
  $('#topic').textContent = d.topic
  const scene = set === 0 ? poster(d) : artwork(d)
  $('#scene').innerHTML = scene
  $('#save-art').href = svgURL(scene)
  $('#save-art').download = filename+'-artwork.svg'

  const inks = $('#inks')
  inks.replaceChildren()
  const code = document.createElement('span')
  code.setAttribute('aria-live','polite')
  const swatches = d.colors.map((color,j) => {
    const button = document.createElement('button')
    const name = ['Ink','Accent','Paper'][j]
    button.title = name + ' ' + color
    button.setAttribute('aria-label', button.title)
    button.style.setProperty('--tone',color)
    button.onclick = () => {
      const sheet = j === 1 ? (d.on === 0 ? black : white) : j === 2 ? black : white
      board.style.setProperty('--sheet',sheet)
      board.style.setProperty('--ink',j === 1 ? (d.on === 0 ? white : black) : color)
      swatches.forEach((s,k) => s.setAttribute('aria-pressed', k === j))
      code.textContent = color
      const logo = mark(d,color)
      $('#mark').innerHTML = logo
      $('#save').href = svgURL(logo)
      $('#save').download = filename+'-'+name.toLowerCase()+'.svg'
      $('#icon').href = svgURL(logo)
    }
    inks.append(button)
    return button
  })
  inks.append(code)
  swatches[0].click()

  $('.small').innerHTML = $('.medium').innerHTML = mark(d,'currentColor')
  $('.big').innerHTML = mark(d,d.detail ? white : 'currentColor')
  $('#scale').innerHTML = [16,24,32,48].map(size =>
    '<div>'+mark(d,'currentColor',size)+size+'</div>').join('')
  $('#palette').innerHTML = d.colors.map(color =>
    '<div><i style="background:'+color+'"></i>'+color+'</div>').join('')
}

const modes = document.querySelectorAll('#backgrounds button')
for (const button of modes) {
  button.onclick = () => {
    $('.proofs').classList.toggle('dark',button.dataset.mode === 'dark')
    modes.forEach(mode => mode.setAttribute('aria-pressed',mode === button))
  }
}
modes[0].click()
function loadDirection() {
  show(Math.max(0, all.findIndex(d => '#'+d.id === location.hash)))
}
window.addEventListener('hashchange', loadDirection)
loadDirection()
