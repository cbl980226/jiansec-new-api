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
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { RecordList } from './components/record-list'

export function ConversationRetention() {
  const { t } = useTranslation()
  const role = useAuthStore((state) => state.auth.user?.role ?? 0)
  if (role < ROLE.ADMIN) {
    return (
      <Alert variant='destructive'>
        <AlertDescription>
          {t('Conversation retention is only available to administrators')}
        </AlertDescription>
      </Alert>
    )
  }
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Conversation records')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <RecordList />
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
