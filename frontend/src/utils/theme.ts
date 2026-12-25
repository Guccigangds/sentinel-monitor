import { definePreset } from '@primeuix/themes'
import Aura from '@primeuix/themes/aura'

/** PrimeVue's Aura preset, mapped onto the tokens in assets/main.css. */
export const SentinelPreset = definePreset(Aura, {
  semantic: {
    primary: {
      50: '#eef6fe',
      100: '#cce3fd',
      200: '#9dc8f7',
      300: '#6aabf1',
      400: '#519ced',
      500: '#338ced',
      600: '#2370cd',
      700: '#1b64be',
      800: '#0f4a96',
      900: '#0e3d7e',
      950: '#0a2a57',
    },
    formField: { paddingX: '0.65rem', paddingY: '0.42rem' },
    colorScheme: {
      light: {
        primary: {
          color: '{primary.700}',
          contrastColor: '#ffffff',
          hoverColor: '{primary.800}',
          activeColor: '{primary.900}',
        },
      },
      dark: {
        surface: {
          0: '#ffffff',
          50: '#eceef1',
          100: '#d5d8dd',
          200: '#bcc1c9',
          300: '#a5abb5',
          400: '#8a909b',
          500: '#6b717c',
          600: '#4a4f58',
          700: '#2a2d33',
          800: '#1f2227',
          900: '#16181c',
          950: '#0f1114',
        },
        primary: {
          color: '{primary.300}',
          contrastColor: '#0a1626',
          hoverColor: '{primary.200}',
          activeColor: '{primary.100}',
        },
      },
    },
  },
})
