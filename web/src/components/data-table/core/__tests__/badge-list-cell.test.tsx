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
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { BadgeListCell } from '../badge-list-cell'

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

it('refits replacement badges after resize and opens every badge when only the overflow button fits', async () => {
  let cellWidth = 100
  const widths = new Map([
    ['Email', 40],
    ['Phone', 40],
    ['Address', 40],
    ['Account', 40],
    ['+2', 20],
  ])
  vi.spyOn(Element.prototype, 'clientWidth', 'get').mockImplementation(
    () => cellWidth
  )
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(
    function (this: Element) {
      const width = widths.get(this.textContent ?? '') ?? cellWidth
      return new DOMRect(0, 0, this.isConnected ? width : 0, 20)
    }
  )
  // jsdom has no layout. Notify observers only when a box they observe changes.
  const subscriptions = new Map<() => void, Map<Element, number>>()
  vi.stubGlobal(
    'ResizeObserver',
    class {
      private readonly boxes = new Map<Element, number>()
      private readonly notify: () => void
      constructor(notify: () => void) {
        this.notify = notify
        subscriptions.set(notify, this.boxes)
      }
      observe(element: Element) {
        this.boxes.set(element, element.getBoundingClientRect().width)
      }
      unobserve(element: Element) {
        this.boxes.delete(element)
      }
      disconnect() {
        subscriptions.delete(this.notify)
      }
    }
  )
  const flushResize = () =>
    act(() => {
      for (const [notify, boxes] of subscriptions) {
        let changed = false
        for (const [element, previous] of boxes) {
          const width = element.getBoundingClientRect().width
          if (previous !== width) changed = true
          boxes.set(element, width)
        }
        if (changed) notify()
      }
    })

  const badges = (labels: string[]) => (
    <BadgeListCell
      fitWidth
      expandable
      items={labels.map((label) => (
        <span key={label}>{label}</span>
      ))}
    />
  )
  const user = userEvent.setup()
  const view = render(badges(['Email', 'Phone']))
  expect(screen.queryByRole('button', { name: 'Show all tags' })).toBeNull()
  view.rerender(badges(['Address', 'Account']))
  flushResize()
  cellWidth = 70
  flushResize()
  expect(
    screen.getByRole('button', { name: 'Show all tags' })
  ).toHaveTextContent('+1')

  widths.set('Address', 80)
  flushResize()
  const overflow = screen.getByRole('button', { name: 'Show all tags' })
  expect(overflow).toHaveTextContent('+2')
  await user.click(overflow)
  const popover = within(await screen.findByRole('dialog'))
  expect(popover.getByText('Address')).toBeVisible()
  expect(popover.getByText('Account')).toBeVisible()
})
