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
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { act, cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

import { RetentionSettings } from '@/features/conversation-retention/components/retention-settings'
import { useSidebarView } from '@/hooks/use-sidebar-view'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { Route as SettingsRoute } from '@/routes/_authenticated/system-settings/route'
import { useAuthStore } from '@/stores/auth-store'

let client: QueryClient

afterEach(() => {
  cleanup()
  client?.clear()
  useAuthStore.getState().auth.reset()
  vi.restoreAllMocks()
})

function Navigation() {
  const sidebar = useSidebarView()
  return (
    <>
      <nav aria-label='Settings navigation'>
        {sidebar.navGroups.flatMap((group) =>
          group.items.map((item) => (
            <div key={item.title}>
              {item.title}
              {item.items?.map((child) => (
                <span key={child.url}>{child.title}</span>
              ))}
            </div>
          ))
        )}
      </nav>
      <Outlet />
    </>
  )
}

async function showSettings(path: string, role: number) {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role })
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data:
        url === '/api/conversation-retention/settings'
          ? { retention_days: 90 }
          : [],
    },
  }))
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  client.setQueryData(['status'], { SidebarModulesAdmin: '' })
  const root = createRootRoute()
  const settings = createRoute({
    getParentRoute: () => root,
    path: '/system-settings',
    beforeLoad: (context) =>
      SettingsRoute.options.beforeLoad?.({
        ...context,
        routeId: '/_authenticated/system-settings',
        context: { queryClient: client },
      }),
    component: Navigation,
  })
  const retention = createRoute({
    getParentRoute: () => settings,
    path: 'conversation-retention',
    component: RetentionSettings,
  })
  const site = createRoute({
    getParentRoute: () => settings,
    path: 'site',
    component: () => <h1>Root settings</h1>,
  })
  const forbidden = createRoute({
    getParentRoute: () => root,
    path: '/403',
    component: () => <h1>Forbidden</h1>,
  })
  const router = createRouter({
    routeTree: root.addChildren([
      settings.addChildren([retention, site]),
      forbidden,
    ]),
    history: createMemoryHistory({ initialEntries: [path] }),
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return { get, router }
}

it('lets administrators open retention settings without loading root options or displaying root navigation', async () => {
  const { get } = await showSettings(
    '/system-settings/conversation-retention',
    ROLE.ADMIN
  )
  expect(
    await screen.findByRole('spinbutton', { name: 'Retention days' })
  ).toHaveValue(90)
  expect(
    screen.getByRole('navigation', { name: 'Settings navigation' })
  ).toHaveTextContent('Conversation retention')
  expect(
    screen.getByRole('navigation', { name: 'Settings navigation' })
  ).not.toHaveTextContent('Site & Branding')
  expect(
    screen.getByRole('navigation', { name: 'Settings navigation' })
  ).not.toHaveTextContent('Log Maintenance')
  expect(get).not.toHaveBeenCalledWith('/api/option/')
  expect(
    get.mock.calls.every(([url]) => !String(url).startsWith('/api/option'))
  ).toBe(true)
})

it('denies root settings when an administrator navigates away from retention settings', async () => {
  const { router } = await showSettings(
    '/system-settings/conversation-retention',
    ROLE.ADMIN
  )
  expect(
    await screen.findByRole('spinbutton', { name: 'Retention days' })
  ).toHaveValue(90)
  await act(() => router.navigate({ to: '/system-settings/site' }))
  expect(
    await screen.findByRole('heading', { name: 'Forbidden' })
  ).toBeVisible()
  expect(
    screen.queryByRole('heading', { name: 'Root settings' })
  ).not.toBeInTheDocument()
})

it('denies ordinary users direct access to retention settings without sending settings requests', async () => {
  const { get } = await showSettings(
    '/system-settings/conversation-retention',
    ROLE.USER
  )
  expect(
    await screen.findByRole('heading', { name: 'Forbidden' })
  ).toBeVisible()
  expect(get).not.toHaveBeenCalled()
})

it('preserves root settings access and navigation for super administrators', async () => {
  await showSettings('/system-settings/site', ROLE.SUPER_ADMIN)
  expect(
    await screen.findByRole('heading', { name: 'Root settings' })
  ).toBeVisible()
  expect(
    screen.getByRole('navigation', { name: 'Settings navigation' })
  ).toHaveTextContent('Site & Branding')
  expect(
    screen.getByRole('navigation', { name: 'Settings navigation' })
  ).toHaveTextContent('Log Maintenance')
  expect(
    screen.getByRole('navigation', { name: 'Settings navigation' })
  ).toHaveTextContent('Conversation retention')
})
