// Each silhouette uses a 100-unit square. Cutouts stay transparent on export.
const designs = [
  {
    id: 'boot', name: 'Boot tape', title: 'The cassette penguin', topic: 'Guest setup',
    story: 'A penguin with tape reels for eyes. The cartridge holds a Linux machine ready to boot inside a Go test.',
    colors: ['#20201E','#FF702F','#F1EFE6'], on: 0,
    path: 'M50 4C29 4 18 19 18 39V47L4 71Q0 79 9 79H18V91H8V96H43V85H57V96H92V91H82V79H91Q100 79 96 71L82 47V39C82 19 71 4 50 4ZM33 26H67A14 14 0 0 1 67 54H33A14 14 0 0 1 33 26ZM33 33A7 7 0 1 0 33 47A7 7 0 1 0 33 33ZM67 33A7 7 0 1 0 67 47A7 7 0 1 0 67 33ZM39 58H61L50 68Z',
    alt: 'An ivory cartridge with a penguin label and black diagonal stripes on an orange surface.',
    draw: cartridge
  },
  {
    id: 'restore', name: 'Restore', title: 'Snapshot layers', topic: 'Restoring snapshots',
    story: 'One snapshot, many copies. The three layers share a center, just as each case starts from the same saved machine.',
    colors: ['#121D39','#274AF2','#E6ECFC'], on: 2,
    path: 'M50 3L98 27L50 51L2 27ZM50 20L36 27L50 34L64 27ZM2 49L16 42L50 59L84 42L98 49L50 73ZM2 71L16 64L50 81L84 64L98 71L50 95Z',
    alt: 'Three blue and white snapshot plates suspended above one another, each with a square cut from its center.',
    draw: plates
  },
  {
    id: 'pair', name: 'Run pair', title: 'Twin prompts', topic: 'Comparing commands',
    story: 'Two prompts share a baseline. RunPair runs commands on separate copies of one machine so a test can compare their output.',
    colors: ['#321029','#DB2257','#FFE7EA'], on: 2,
    path: 'M1 16H23L47 44L23 72H1L25 44ZM49 16H71L95 44L71 72H49L73 44ZM1 80H95V93H1Z',
    alt: 'Two embossed terminal keys marked A and B on a crimson surface.',
    draw: keys
  },
  {
    id: 'queue', name: 'Net queue', title: 'Crossed paths', topic: 'Message ordering',
    story: 'Two cables cross on a patch panel. NetQueue lets a test choose which guest message arrives first.',
    colors: ['#102F23','#AFE649','#EFF3DF'], on: 0,
    path: 'M5 17H21Q37 17 49 35L64 57Q69 65 76 65V54L99 74L76 94V83Q60 83 49 65L34 43Q29 35 21 35H5ZM5 65H21Q28 65 34 57L37 53L47 68Q36 83 21 83H5ZM53 32Q64 17 76 17V6L99 26L76 46V35Q70 35 65 43L63 47Z',
    alt: 'A dark green network patch panel with four ports and crossing lime cables.',
    draw: patch
  }
]

function mark(d, color, size) {
  const width = size ? ' width="'+size+'" height="'+size+'"' : ''
  const units = d.units || 100
  const accent = color === d.colors[1] ? d.colors[2] : d.colors[1]
  const detail = d.detail ? `<path fill="${accent}" d="${d.detail}"/>` : ''
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${units} ${units}"${width} aria-hidden="true"><path fill="${color}" fill-rule="evenodd" d="${d.path}"/>${detail}</svg>`
}

function stamp(d,x,y,size,color) {
  return `<g transform="translate(${x} ${y}) scale(${size/100})"><path fill="${color}" fill-rule="evenodd" d="${d.path}"/></g>`
}

function repeat(n, fn) {
  return Array.from({length:n}, (_,i) => fn(i)).join('')
}

function artwork(d) {
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 624" role="img" aria-label="${d.alt}" font-family="Helvetica Neue,Arial,sans-serif">
    <defs>
      <linearGradient id="light" x2="1" y2=".94">
        <stop stop-color="#fff" stop-opacity=".26"/><stop offset=".52" stop-color="#fff" stop-opacity="0"/><stop offset="1" stop-color="#150d04" stop-opacity=".22"/>
      </linearGradient>
      <filter id="shadow" x="-60%" y="-60%" width="240%" height="240%">
        <feDropShadow dx="15" dy="30" stdDeviation="16" flood-color="#170c04" flood-opacity=".35"/>
        <feDropShadow dx="3" dy="10" stdDeviation="3" flood-color="#170c04" flood-opacity=".24"/>
      </filter>
      <filter id="texture"><feTurbulence type="fractalNoise" baseFrequency=".7" numOctaves="3" stitchTiles="stitch"/></filter>
    </defs>
    <path fill="${d.colors[1]}" d="M0 0h800v624H0z"/>
    <path fill="url(#light)" d="M0 0h800v624H0z"/>
    ${d.draw(d)}
    <path fill="#888" filter="url(#texture)" opacity=".19" pointer-events="none" d="M0 0h800v624H0z"/>
  </svg>`
}

function screw(x,y) {
  return `<g transform="translate(${x} ${y})"><circle cy="2" r="10" fill="#fff" opacity=".64"/><circle r="10" fill="#24211b"/><circle cy="1" r="8" fill="#aaa695"/><path d="M-4-4L4 4M4-4L-4 4" stroke="#292822" stroke-width="3"/></g>`
}

function cartridge(d) {
  const [black,accent] = d.colors
  const body = 'M-233-196H205L248-153V175Q248 193 230 193H-230Q-248 193-248 175V-181Q-248-196-233-196Z'
  return `<g transform="translate(394 291) rotate(-13) skewX(-5)">
    <path d="${body}" transform="translate(3 20)" fill="#716a5b" filter="url(#shadow)"/>
    ${repeat(18,i=>`<path d="${body}" transform="translate(${(18-i)*.16} ${18-i})" fill="${i===7||i===8?'#615b4d':'#aaa391'}"/>`)}
    <path d="${body}" fill="#eee9d8" stroke="#fffcef" stroke-width="3"/>
    <path d="${body}" fill="url(#light)"/>
    ${screw(-218,-165)}${screw(-218,162)}${screw(218,162)}
    ${repeat(10,i=>`<path d="M-248 ${-112+24*i}h31m434 0h31" stroke="#fffcf0" stroke-width="10"/><path d="M-248 ${-114+24*i}h31m434 0h31" stroke="#999587" stroke-width="8"/>`)}
    <rect x="-193" y="-165" width="386" height="303" rx="15" fill="#9d9687" stroke="#fff9ee" stroke-width="3"/>
    <rect x="-189" y="-160" width="378" height="294" rx="12" fill="${black}"/>
    <path fill="${accent}" d="M-189-92H189V78H-189Z"/>
    <text x="-165" y="-115" fill="#fffbee" font-size="37" font-weight="bold" letter-spacing="-2">fuzztape-linux</text>
    <text x="159" y="-116" text-anchor="end" fill="#fffbee" font-size="19" font-family="monospace">01</text>
    ${stamp(d,-168,-80,146,black)}
    ${repeat(5,i=>`<path d="M${-16+i*32} 78l61-170h16L${i*32} 78Z" fill="${black}"/>`)}
    <g fill="#fffbee"><text x="-164" y="113" font-size="16" font-weight="bold" letter-spacing="2">LINUX / ARM64</text>
    ${repeat(25,i=>`<rect x="${37+5*i}" y="92" width="${(i*13%7)%4+1}" height="26"/>`)}</g>
    <path d="M-20 156H20L0 176Z" fill="#8e887a"/>
  </g>`
}

function plates(d) {
  const [black,accent,white] = d.colors
  const shape='M0-137L253 0L0 137L-253 0Z M0-44L-81 0L0 44L81 0Z'
  return repeat(3,i=>{
    const color=[black,accent,white][i], ink=[white,white,accent][i]
    return `<g transform="translate(396 ${400-105*i})" fill-rule="evenodd">
      <path d="${shape}" fill="${black}" transform="translate(0 21)" filter="url(#shadow)"/>
      <path d="M-253 0L0 137L253 0V22L0 159L-253 22ZM-81 0L0-44L81 0L60 11L0-21L-60 11Z" fill="${color}"/>
      <path d="M-253 0L0 137L253 0V22L0 159L-253 22ZM-81 0L0-44L81 0L60 11L0-21L-60 11Z" fill="black" opacity=".3"/>
      <path d="${shape}" fill="${color}" stroke="${white}" stroke-width="1.8"/>
      <path d="${shape}" fill="url(#light)"/>
      <g transform="matrix(.94 .51 -.94 .51 -163 20)">
        ${stamp(d,0,-38,40,ink)}
        <text x="47" y="-12" font-size="17" font-weight="bold" fill="${ink}">fuzztape-linux</text>
      </g>
      ${repeat(9,k=>`<path stroke="${ink}" stroke-width="4" d="M${146+9*k} ${66-4.85*k}v10"/>`)}
    </g>`
  })
}

function keys(d) {
  const [black,,white] = d.colors
  return `<g transform="translate(391 280) rotate(-17) skewX(-4)">${repeat(2,i=>{
    const body=i?white:black, ink=i?black:white
    return `<g transform="translate(${i?145:-145} 0)">
      <rect x="-135" y="-94" rx="23" width="270" height="253" fill="${body}" filter="url(#shadow)"/>
      <rect x="-135" y="-94" rx="23" width="270" height="253" fill="black" opacity=".28"/>
      <path d="M-134 119L-115-108Q-114-130-92-130H93Q113-130 115-108L134 119Q135 140 112 140H-113Q-135 140-134 119" fill="${body}"/>
      <path d="M-134 119L-115-108H115L134 119Q135 140 112 140H-113Q-135 140-134 119" fill="url(#light)"/>
      <rect x="-116" y="-135" width="232" height="213" rx="23" fill="${body}" stroke="#fff" stroke-opacity=".42" stroke-width="3"/>
      <text x="-92" y="-57" font-size="68" font-weight="bold" fill="${ink}">${i?'B':'A'}</text>
      ${stamp(d,17,-25,79,ink)}
      <text x="0" y="122" text-anchor="middle" font-size="20" fill="${ink}" font-weight="bold" letter-spacing="-1">fuzztape-linux</text>
    </g>`
  })}</g>`
}

function patch(d) {
  const [black,accent,white]=d.colors
  return `<g transform="translate(395 300) rotate(10)">
    <rect x="-267" y="-174" width="534" height="376" rx="28" fill="#081b14" filter="url(#shadow)"/>
    <rect x="-267" y="-196" width="534" height="380" rx="28" fill="${black}" stroke="#496451" stroke-width="4"/>
    ${screw(-236,-165)}${screw(236,-165)}${screw(-236,153)}${screw(236,153)}
    ${stamp(d,-117,-179,48,accent)}
    <text x="-57" y="-144" fill="${white}" font-size="30" font-weight="bold" letter-spacing="-1.5">fuzztape-linux</text>
    ${repeat(4,i=>`<g transform="translate(${i%2?161:-161} ${i<2?-53:83})"><circle r="47" fill="${white}"/><circle r="41" fill="#081712"/><circle r="29" fill="#667b66"/><circle r="24" fill="#111f15"/></g>`)}
    ${repeat(2,i=>`<g transform="${i?'translate(0 30) scale(1 -1)':'translate(0 0)'}" filter="url(#shadow)" stroke-linecap="round">
      <path d="M-161-53C-22-126 12 149 161 83" stroke="${i?accent:white}" stroke-width="32" fill="none"/>
      <path d="M-161-57C-22-130 12 145 161 79" stroke="white" opacity=".48" stroke-width="6" fill="none"/>
    </g>`)}
  </g>`
}
