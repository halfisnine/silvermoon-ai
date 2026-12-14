/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRouteWithContext,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { act, cleanup, render, renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { Route as RankingsRoute } from '@/routes/rankings'
import { useAuthStore } from '@/stores/auth-store'

import { useTopNavLinks } from '../use-top-nav-links'

type RankingsGuard = (context: {
  context: { queryClient: QueryClient }
  location: { href: string }
}) => Promise<void>

let queryClient: QueryClient

beforeEach(() => {
  queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  window.localStorage.clear()
  useAuthStore.getState().auth.reset()
  vi.spyOn(window, 'scrollTo').mockImplementation(() => undefined)
})

afterEach(() => {
  cleanup()
  queryClient.clear()
  useAuthStore.getState().auth.reset()
  window.localStorage.clear()
  vi.restoreAllMocks()
})

it.each([
  {
    name: 'disabled for guests',
    role: ROLE.GUEST,
    config: false,
    destination: '/',
    visible: false,
  },
  {
    name: 'disabled for ordinary users',
    role: ROLE.USER,
    config: { enabled: false, requireAuth: false },
    destination: '/',
    visible: false,
  },
  {
    name: 'disabled but available to administrators',
    role: ROLE.ADMIN,
    config: { enabled: false, requireAuth: false },
    destination: '/rankings',
    visible: true,
  },
  {
    name: 'disabled but available to super administrators',
    role: ROLE.SUPER_ADMIN,
    config: { enabled: false, requireAuth: false },
    destination: '/rankings',
    visible: true,
  },
  {
    name: 'legacy disabled setting for administrators',
    role: ROLE.ADMIN,
    config: false,
    destination: '/rankings',
    visible: true,
  },
  {
    name: 'disabled and login required for administrators',
    role: ROLE.ADMIN,
    config: { enabled: false, requireAuth: true },
    destination: '/rankings',
    visible: true,
  },
  {
    name: 'public access for guests',
    role: ROLE.GUEST,
    config: { enabled: true, requireAuth: false },
    destination: '/rankings',
    visible: true,
  },
  {
    name: 'login required for guests',
    role: ROLE.GUEST,
    config: { enabled: true, requireAuth: true },
    destination: '/sign-in',
    visible: true,
  },
  {
    name: 'login required for ordinary users',
    role: ROLE.USER,
    config: { enabled: true, requireAuth: true },
    destination: '/rankings',
    visible: true,
  },
])(
  'keeps navigation and direct page access consistent when $name',
  async (scenario) => {
    if (scenario.role !== ROLE.GUEST) {
      useAuthStore.getState().auth.setUser({
        id: 1,
        username: 'rankings-reader',
        role: scenario.role,
      })
    }
    queryClient.setQueryData(['status'], {
      HeaderNavModules: { rankings: scenario.config },
    })
    function Wrapper(props: { children: ReactNode }) {
      return (
        <QueryClientProvider client={queryClient}>
          {props.children}
        </QueryClientProvider>
      )
    }
    const links = renderHook(() => useTopNavLinks(), { wrapper: Wrapper })
    expect(links.result.current.some((link) => link.href === '/rankings')).toBe(
      scenario.visible
    )
    if (scenario.destination === '/sign-in') {
      expect(
        links.result.current.find((link) => link.href === '/rankings')
          ?.requiresAuth
      ).toBe(true)
    }

    const root = createRootRouteWithContext<{ queryClient: QueryClient }>()()
    const router = createRouter({
      routeTree: root.addChildren([
        createRoute({ getParentRoute: () => root, path: '/' }),
        createRoute({
          getParentRoute: () => root,
          path: '/rankings',
          beforeLoad: RankingsRoute.options.beforeLoad as RankingsGuard,
        }),
        createRoute({ getParentRoute: () => root, path: '/sign-in' }),
      ]),
      history: createMemoryHistory({
        initialEntries: ['/rankings?period=month'],
      }),
      context: { queryClient },
    })
    render(<RouterProvider router={router} />, { wrapper: Wrapper })
    await act(() => router.load())
    expect(router.state.location.pathname).toBe(scenario.destination)
    if (scenario.destination === '/sign-in') {
      expect(router.state.location.search).toMatchObject({
        redirect: '/rankings?period=month',
      })
    }
  }
)

it('removes the private rankings entry immediately when an administrator logs out', () => {
  queryClient.setQueryData(['status'], {
    HeaderNavModules: { rankings: false },
  })
  useAuthStore
    .getState()
    .auth.setUser({ id: 1, username: 'admin', role: ROLE.ADMIN })
  function Wrapper(props: { children: ReactNode }) {
    return (
      <QueryClientProvider client={queryClient}>
        {props.children}
      </QueryClientProvider>
    )
  }
  const links = renderHook(() => useTopNavLinks(), { wrapper: Wrapper })
  expect(links.result.current.some((link) => link.href === '/rankings')).toBe(
    true
  )
  act(() => useAuthStore.getState().auth.reset())
  expect(links.result.current.some((link) => link.href === '/rankings')).toBe(
    false
  )
})
