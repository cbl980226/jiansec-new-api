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
export const sensitiveDataCategories: Record<string, string> = {
  email: 'Email address',
  phone: 'Phone number',
  id_card: 'ID card number',
  bank_card: 'Bank card number',
  api_key: 'API key',
  ip: 'IP address',
  ipv4: 'IP address',
  ipv6: 'IP address',
  password: 'Password',
  custom: 'Custom rule',
  private_person: 'Person name',
  private_address: 'Physical address',
  private_date: 'Personal date',
  account: 'Account identifier',
  url: 'URL',
  common_secret: 'General credential',
}
