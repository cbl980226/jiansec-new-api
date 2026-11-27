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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { FormProvider, useForm } from 'react-hook-form'
import { expect, it } from 'vitest'

import { AuditAllowlist } from '../components/audit-allowlist'
import type { AuditSettings } from '../types'

function AllowlistForm() {
  const form = useForm<AuditSettings>({
    defaultValues: { policy: { allowlist: [] } },
  })
  return (
    <FormProvider {...form}>
      <AuditAllowlist />
    </FormProvider>
  )
}

it.each([
  ['192.0.2.17/24', '192.0.2.0/24'],
  ['2001:DB8:1234::17/48', '2001:db8:1234::/48'],
])(
  'adds %s as its network and refuses an equivalent CIDR',
  async (input, network) => {
    const user = userEvent.setup()
    render(<AllowlistForm />)
    await user.selectOptions(
      screen.getByRole('combobox', { name: 'Match type' }),
      'ip_cidr'
    )
    const field = screen.getByRole('textbox', { name: 'Match value' })
    const add = screen.getByRole('button', { name: 'Add to allowlist' })
    await user.type(field, input)
    await user.click(add)
    expect(screen.getByRole('cell', { name: network })).toBeVisible()
    await user.type(field, network)
    await user.click(add)
    expect(screen.getAllByRole('button', { name: 'Remove' })).toHaveLength(1)
    expect(field).toHaveValue(network)
  }
)

it('keeps a numeric domain suffix distinct from an IP address', async () => {
  const user = userEvent.setup()
  render(<AllowlistForm />)
  await user.selectOptions(
    screen.getByRole('combobox', { name: 'Match type' }),
    'domain_suffix'
  )
  await user.type(
    screen.getByRole('textbox', { name: 'Match value' }),
    '.127.1.'
  )
  await user.click(screen.getByRole('button', { name: 'Add to allowlist' }))
  expect(screen.getByRole('cell', { name: '127.1' })).toBeVisible()
})
