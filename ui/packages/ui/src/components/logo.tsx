import { type ComponentProps } from "solid-js"

export const Mark = (props: { class?: string }) => {
  return (
    <svg
      data-component="logo-mark"
      classList={{ [props.class ?? ""]: !!props.class }}
      viewBox="0 0 512 512"
      fill="none"
      xmlns="http://www.w3.org/2000/svg"
    >
      <g stroke="var(--icon-weak-base)" stroke-linecap="round" opacity="0.7">
        <line x1="162" y1="168" x2="342" y2="132" stroke-width="10" stroke-dasharray="12 16" />
        <line x1="292" y1="204" x2="250" y2="284" stroke-width="10" />
        <line x1="250" y1="290" x2="246" y2="384" stroke-width="10" />
        <line x1="254" y1="382" x2="404" y2="334" stroke-width="10" stroke-dasharray="12 16" />
      </g>
      <g
        stroke="var(--icon-strong-base)"
        stroke-width="26"
        stroke-linecap="round"
        stroke-linejoin="round"
        fill="none"
      >
        <path d="M180 144 C168 112 184 90 210 96 C222 99 224 114 218 134" />
        <path d="M174 162 C218 122 276 110 326 122" />
        <path d="M358 142 C402 174 416 206 392 220 C366 234 328 218 310 212" />
        <path d="M144 196 C106 248 106 322 142 350 C172 372 204 324 220 282 C230 294 240 294 248 288" />
        <path d="M312 216 C318 264 294 298 262 296" />
        <path d="M396 226 C428 258 438 296 416 312 C394 326 364 316 348 318 C342 358 296 376 254 360" />
        <path d="M156 356 C168 394 192 414 214 406" />
        <path d="M226 408 C258 442 296 446 318 424 C324 414 326 394 326 382" />
        <path d="M328 380 L388 378 C396 396 390 420 374 434 C354 446 334 436 322 422" />
      </g>
      <g fill="#EAB308">
        <path d="M158 140 L166 159 L186 161 L170 174 L175 193 L158 182 L141 193 L146 174 L130 161 L150 159 Z" />
        <path d="M292 178 L300 197 L320 199 L304 212 L309 231 L292 220 L275 231 L280 212 L264 199 L284 197 Z" />
        <path d="M250 258 L258 277 L278 279 L262 292 L267 311 L250 300 L233 311 L238 292 L222 279 L242 277 Z" />
        <path d="M406 308 L414 327 L434 329 L418 342 L423 361 L406 350 L389 361 L394 342 L378 329 L398 327 Z" />
      </g>
    </svg>
  )
}

export const Splash = (props: Pick<ComponentProps<"svg">, "ref" | "class">) => {
  return (
    <svg
      ref={props.ref}
      data-component="logo-splash"
      classList={{ [props.class ?? ""]: !!props.class }}
      viewBox="0 0 512 512"
      fill="none"
      xmlns="http://www.w3.org/2000/svg"
    >
      <g stroke="var(--icon-base)" stroke-linecap="round" opacity="0.55">
        <line x1="162" y1="168" x2="342" y2="132" stroke-width="4" stroke-dasharray="8 10" />
        <line x1="292" y1="204" x2="250" y2="284" stroke-width="4" />
        <line x1="152" y1="286" x2="244" y2="284" stroke-width="3.5" stroke-dasharray="6 9" />
        <line x1="250" y1="290" x2="246" y2="384" stroke-width="4" />
        <line x1="254" y1="382" x2="404" y2="334" stroke-width="4" stroke-dasharray="7 9" />
      </g>
      <g
        stroke="var(--icon-strong-base)"
        stroke-width="18"
        stroke-linecap="round"
        stroke-linejoin="round"
        fill="none"
      >
        <path d="M180 144 C168 112 184 90 210 96 C222 99 224 114 218 134" />
        <path d="M174 162 C218 122 276 110 326 122" />
        <path d="M358 142 C402 174 416 206 392 220 C366 234 328 218 310 212" />
        <path d="M144 196 C106 248 106 322 142 350 C172 372 204 324 220 282 C230 294 240 294 248 288" />
        <path d="M312 216 C318 264 294 298 262 296" />
        <path d="M396 226 C428 258 438 296 416 312 C394 326 364 316 348 318 C342 358 296 376 254 360" />
        <path d="M156 356 C168 394 192 414 214 406" />
        <path d="M226 408 C258 442 296 446 318 424 C324 414 326 394 326 382" />
        <path d="M328 380 L388 378 C396 396 390 420 374 434 C354 446 334 436 322 422" />
      </g>
      <g fill="#EAB308">
        <path d="M158 148 L164 163 L180 164 L167 174 L172 189 L158 180 L144 189 L149 174 L136 164 L152 163 Z" />
        <path d="M342 119 L346 129 L357 130 L349 137 L352 147 L342 141 L332 147 L335 137 L327 130 L338 129 Z" />
        <path d="M292 184 L298 199 L314 200 L301 210 L306 225 L292 216 L278 225 L283 210 L270 200 L286 199 Z" />
        <path d="M148 269 L153 281 L165 286 L153 291 L148 303 L143 291 L131 286 L143 281 Z" />
        <path d="M250 264 L256 279 L272 280 L259 290 L264 305 L250 296 L236 305 L241 290 L228 280 L244 279 Z" />
        <path d="M336 254 L340 264 L350 265 L342 272 L345 282 L336 276 L327 282 L330 272 L322 265 L332 264 Z" opacity="0.88" />
        <path d="M246 374 L249 382 L258 383 L251 389 L254 397 L246 392 L238 397 L241 389 L234 383 L243 382 Z" opacity="0.9" />
        <path d="M406 314 L412 329 L428 330 L415 340 L420 355 L406 346 L392 355 L397 340 L384 330 L400 329 Z" />
      </g>
    </svg>
  )
}

export const Logo = (props: { class?: string }) => {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 234 42"
      fill="none"
      classList={{ [props.class ?? ""]: !!props.class }}
    >
      <g>
        {/* p */}
        <path d="M18 30H6V18H18V30Z" fill="var(--icon-weak-base)" />
        <path d="M6 30H18V12H6V30ZM24 36H6V42H0V6H24V36Z" fill="var(--icon-base)" />
        {/* i */}
        <path d="M51 30H45V18H51V30Z" fill="var(--icon-weak-base)" />
        <path d="M45 6H39V0H45V6ZM45 12V30H51V36H33V30H39V18H33V12H45Z" fill="var(--icon-base)" />
        {/* n */}
        <path d="M78 36H66V18H78V36Z" fill="var(--icon-weak-base)" />
        <path d="M78 12H66V36H60V6H78V12ZM84 36H78V12H84V36Z" fill="var(--icon-base)" />
        {/* e */}
        <path d="M114 24V30H96V24H114Z" fill="var(--icon-weak-base)" />
        <path d="M114 24H96V30H114V36H90V6H114V24ZM96 18H108V12H96V18Z" fill="var(--icon-base)" />
        {/* c */}
        <path d="M144 30H126V18H144V30Z" fill="var(--icon-weak-base)" />
        <path d="M144 12H126V30H144V36H120V6H144V12Z" fill="var(--icon-strong-base)" />
        {/* o */}
        <path d="M168 30H156V18H168V30Z" fill="var(--icon-weak-base)" />
        <path d="M168 12H156V30H168V12ZM174 36H150V6H174V36Z" fill="var(--icon-strong-base)" />
        {/* d */}
        <path d="M198 30H186V18H198V30Z" fill="var(--icon-weak-base)" />
        <path d="M198 12H186V30H198V12ZM204 36H180V6H198V0H204V36Z" fill="var(--icon-strong-base)" />
        {/* e */}
        <path d="M234 24V30H216V24H234Z" fill="var(--icon-weak-base)" />
        <path d="M216 12V18H228V12H216ZM234 24H216V30H234V36H210V6H234V24Z" fill="var(--icon-strong-base)" />
      </g>
    </svg>
  )
}
