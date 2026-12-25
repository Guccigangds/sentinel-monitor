import type { InjectionKey, Ref } from 'vue'

export const pageTitleKey: InjectionKey<Ref<string>> = Symbol('page title')
