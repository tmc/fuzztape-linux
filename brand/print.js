// Two spot colors on cream stock. Holes are transparent in the marks.
const punch = 'M5 93L17 53H5L11 34H23L25 28Q31 6 55 6H98L90 28H58Q52 28 51 34H82L76 53H45L32 93Z'
const holes = 'M49 17a5.5 5.5 0 1 0 11 0a5.5 5.5 0 1 0-11 0M68 17a5.5 5.5 0 1 0 11 0a5.5 5.5 0 1 0-11 0'
// Keep the parent mark in its original 64-unit coordinate system.
const parentPunch = 'M4 60L12 34H4L8 22H16L17 18Q21 4 36 4H64L59 18H38Q34 18 33 22H53L49 34H29L21 60ZM32 11a3.5 3.5 0 1 0 7 0a3.5 3.5 0 1 0-7 0M44 11a3.5 3.5 0 1 0 7 0a3.5 3.5 0 1 0-7 0'
const bill = 'M34 16H49L41 25Z'
const prints = [
  {
    id:'beak', name:'Beak', title:'Punch with a beak', topic:'Booting Linux',
    story:'The same f, the same two holes. One orange fold turns the holes into eyes and gives the Linux package its own face.',
    colors:['#1845EB','#FF571D','#FFF1D9'], on:0,
    path:parentPunch, units:64, detail:bill,
    alt:'The original cobalt Punch mark with a small orange beak above its crossbar and a halftone offset print.',
    draw:beakPrint
  },
  {
    id:'tux', name:'Tux', title:'The seated penguin', topic:'Linux guests',
    story:'A round belly, wide feet and a pair of punched eyes. The seated penguin carries the original f on its chest.',
    colors:['#102456','#FF761B','#FFF1D9'], on:0,
    path:'M50 4C32 4 27 16 26 31C25 44 5 54 5 74Q5 81 16 76Q19 94 50 94Q81 94 84 76Q95 81 95 74C95 54 75 44 74 31C73 16 68 4 50 4ZM50 36C32 36 19 65 27 76Q32 86 50 86Q68 86 73 76C81 65 68 36 50 36ZM35 24a6 7 0 1 0 12 0a6 7 0 1 0-12 0M53 24a6 7 0 1 0 12 0a6 7 0 1 0-12 0',
    detail:'M35 34Q50 24 65 34Q50 49 35 34ZM6 82Q10 77 13 70Q17 64 25 70L39 86Q43 96 32 96L7 91Q0 88 6 82ZM94 82Q90 77 87 70Q83 64 75 70L61 86Q57 96 68 96L93 91Q100 88 94 82Z',
    alt:'A seated navy penguin with orange webbed feet, a Punch chest emblem and a loop of paper tape behind it.',
    draw:tuxPrint
  },
  {
    id:'rookery', name:'Punch bird', title:'The tape penguin', topic:'Booting Linux',
    story:'Two punch holes become a penguin’s eyes. The crossbar of the f spreads into flippers, with a little beak cut from the fold.',
    colors:['#1845EB','#FF571D','#FFF1D9'], on:0,
    path:'M5 94L18 55H1L12 36H25L27 30Q33 6 56 6H71Q91 6 88 26L86 36L98 55H47L34 94Z'+holes+'M53 29H72L60 41Z',
    alt:'A blue penguin with perforated tape flippers, an orange beak and orange feet, printed on cream paper.',
    draw:bird
  },
  {
    id:'shell', name:'Shell', title:'The Linux prompt', topic:'Running commands',
    story:'Punch keeps its two holes and gains a terminal cursor. Inside the test, a command runs in a fresh copy of the Linux guest.',
    colors:['#143DD4','#FA5216','#FFECCA'], on:0,
    path:punch+holes+'M45 75H94L88 93H39Z',
    alt:'Two lengths of punched tape form a shell prompt above a vermilion cursor.',
    draw:promptPrint
  },
  {
    id:'fork', name:'Fork', title:'Parallel tapes', topic:'Comparing guests',
    story:'A second strip follows the stem of Punch. RunPair starts two commands from the same snapshot so you can compare what they do.',
    colors:['#1038C9','#FF6125','#FFF1D9'], on:0,
    path:punch+holes+'M51 60H77L66 93H40Z',
    alt:'Blue and orange punched tapes peel apart in two parallel loops.',
    draw:forkPrint
  }
]

function poster(d) {
  const [blue,orange,paper] = d.colors
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 800 624" role="img" aria-label="${d.alt}">
    <defs>
      <pattern id="dots" width="12" height="12" patternUnits="userSpaceOnUse" patternTransform="rotate(27)">
        <circle cx="6" cy="6" r="5" fill="${orange}"/>
      </pattern>
      <pattern id="screen" width="1.2" height="1.2" patternUnits="userSpaceOnUse" patternTransform="rotate(27)"><circle cx=".6" cy=".6" r=".51" fill="${orange}"/></pattern>
      <linearGradient id="fade"><stop stop-color="white" stop-opacity="0"/><stop offset=".52" stop-color="white"/></linearGradient>
      <mask id="press" maskUnits="userSpaceOnUse" x="-400" y="-400" width="1600" height="1500"><path fill="url(#fade)" d="M-100 -400H1000V1100H-100Z"/></mask>
      <filter id="grain"><feTurbulence type="fractalNoise" baseFrequency=".45" numOctaves="3"/></filter>
    </defs>
    <path fill="${paper}" d="M0 0H800V624H0Z"/>
    ${d.draw(blue,orange,paper)}
    <rect width="800" height="624" filter="url(#grain)" opacity=".34" style="mix-blend-mode:multiply"/>
  </svg>`
}

// Print a strip twice, leaving the orange screen visible at the left edge.
function tape(path, width, ink, paper) {
  return `<g fill="none" stroke-width="${width}">
    <path d="${path}" transform="translate(3 3)" stroke="url(#dots)"/>
    <path d="${path}" mask="url(#press)" stroke="${ink}"/>
    <path d="${path}" stroke="${paper}" stroke-linecap="round" stroke-width="${width*.26}" stroke-dasharray=".1 ${width*.68}"/>
  </g>`
}

function bird(blue,orange,paper) {
  return `<circle cx="547" cy="214" r="174" fill="url(#dots)"/>
    <path fill="${orange}" d="M246 534q28-49 112-46v62H224ZM442 488q84-3 112 46l22 16H442Z"/>
    <path fill="${blue}" d="M216 497L247 215a153 153 0 0 1 306 0l31 282Z"/>
    <path fill="${paper}" d="M284 497V365a116 116 0 0 1 232 0v132Z"/>
    ${tape('M-50 569L273 267Q302 239 332 240H468Q498 239 527 267L856 569',68,blue,paper)}
    <rect x="293" y="136" width="214" height="86" rx="43" fill="${paper}"/>
    <g fill="${blue}"><circle cx="347" cy="179" r="22"/><circle cx="453" cy="179" r="22"/></g>
    <path fill="${orange}" d="M353 211H447L400 266Z"/>
    <g transform="translate(351 330)"><path fill="${blue}" fill-rule="evenodd" d="${punch+holes}"/></g>`
}

function promptPrint(blue,orange,paper) {
  return `<path fill="${orange}" d="M406 449H751L722 533H377Z"/>
    ${tape('M-55 0L366 247Q405 270 366 293L-55 540',91,blue,paper)}
    ${tape('M42 -66L457 178Q611 270 457 362L-71 672',82,blue,paper)}`
}

function forkPrint(blue,orange,paper) {
  return `<g transform="rotate(-19 400 312)">
    ${tape('M-120 108H511A204 204 0 0 1 511 516H-120',85,blue,paper)}
    ${tape('M-120 209H511A103 103 0 0 1 511 415H-120',85,orange,paper)}
    ${tape('M-120 312H489',77,blue,paper)}
  </g>`
}

function beakPrint(blue,orange,paper) {
  return `<g transform="translate(92 26) scale(8.85)" fill-rule="evenodd">
    <path transform="translate(-3 2.5)" fill="url(#screen)" d="${parentPunch}"/>
    <g fill="${paper}"><circle cx="35.5" cy="11" r="3.6"/><circle cx="47.5" cy="11" r="3.6"/></g>
    <path fill="${blue}" d="${parentPunch}"/>
    <path fill="${orange}" d="${bill}"/>
  </g>`
}

function tuxPrint(blue,orange,paper) {
  return `<circle cx="410" cy="299" r="264" fill="url(#dots)"/>
    ${tape('M-40 404Q176 196 400 327T860 198',78,blue,paper)}
    <g transform="translate(400 0)">
      <path fill="${blue}" d="M0 54C-119 54-121 152-128 205C-135 265-245 333-242 421Q-239 465-183 427Q-175 542 0 542Q175 542 183 427Q239 465 242 421C245 333 135 265 128 205C121 152 119 54 0 54Z"/>
      <path fill="${paper}" d="M0 208C-87 208-176 378-114 445Q-77 493 0 493Q77 493 114 445C176 378 87 208 0 208Z"/>
      ${[-1,1].map(side=>`<g transform="scale(${side} 1)">
        <ellipse cx="41" cy="160" rx="36" ry="48" fill="${paper}"/>
        <ellipse cx="33" cy="169" rx="16" ry="24" fill="${blue}"/>
        <circle cx="28" cy="158" r="5" fill="${paper}"/>
        <path fill="${orange}" stroke="${blue}" stroke-width="6" d="M64 494L122 403Q151 366 166 417Q169 431 189 437Q212 440 211 458Q210 478 231 489Q258 515 220 523L108 549Q40 558 64 494Z"/>
      </g>`).join('')}
      <path fill="${orange}" d="M-78 206Q0 149 78 206Q0 290-78 206Z"/>
      <path d="M-56 208Q0 231 56 208" stroke="${blue}" stroke-width="5" fill="none" stroke-linecap="round"/>
      <path transform="translate(-69 282) scale(2.1)" fill="${blue}" fill-rule="evenodd" d="${parentPunch}"/>
    </g>`
}
