import { defineStore } from 'pinia'

import { errorMessageFrom } from '@/api/errorMessages'
import {
  clearFolder as clearFolderRequest,
  createFolder as createFolderRequest,
  deleteFolder as deleteFolderRequest,
  listFolderStats,
  listFolders,
  markFolderRead as markFolderReadRequest,
  renameFolder as renameFolderRequest,
} from '@/api/mail'
import type { Id, MailDraft, MailFolder, MailFolderStat } from '@/types'

/**
 * 邮箱文件夹：侧栏的邮件子菜单、邮件页的文件夹管理与「移动到」下拉共用这一份。
 */
export const useMailStore = defineStore('mail', {
  state: () => ({
    /** 接口返回的文件夹列表：系统文件夹 + 自定义文件夹。 */
    folders: [] as MailFolder[],
    /** 读取失败的原因；空串 = 没出错。 */
    error: '',
    /** 已经成功读过一次；读取失败不算读过一次。 */
    loaded: false,
    /** 各文件夹的统计（含未读数）；空数组 = 还没读到或读取失败。 */
    folderStats: [] as MailFolderStat[],
    /** 统计读取失败的原因；空串 = 没出错。 */
    statsError: '',
    /** 邮件列表的版本号：清空、全部已读这类操作会把它加一，列表页据此刷新。 */
    revision: 0,
    /** 待灌进写信页的草稿：回复或转发带过来的收件人、主题与正文。 */
    draft: null as MailDraft | null,
  }),
  getters: {
    /** 自定义文件夹：系统文件夹是固定名字，不必单独维护一份。 */
    customFolders: (state) => state.folders.filter((folder) => !folder.system),
    /** 文件夹键 → 未读邮件数（父文件夹已含子文件夹）。 */
    unreadCounts: (state): Map<string, number> => {
      const counts = new Map<string, number>()
      for (const stat of state.folderStats) counts.set(stat.folder, stat.unread_count)
      return counts
    },
  },
  actions: {
    /** 读一次文件夹列表；读过就不重复请求。 */
    async loadFolders() {
      if (this.loaded) return
      await this.refreshFolders()
    },
    /** 重新读一次文件夹列表：文件夹增删改之后要拿最新的。 */
    async refreshFolders() {
      this.error = ''
      try {
        this.folders = await listFolders()
        this.loaded = true
      } catch (err) {
        this.error = errorMessageFrom(err)
        this.folders = []
        this.loaded = false
      }
    },
    /** 重读文件夹统计（侧栏的未读角标）。失败记进 statsError，由侧栏显示，不静默清零。 */
    async refreshFolderStats() {
      this.statsError = ''
      try {
        const result = await listFolderStats()
        this.folderStats = result.folders
      } catch (err) {
        this.statsError = errorMessageFrom(err)
        this.folderStats = []
      }
    },
    /** 新建自定义文件夹；parentId 为 0 表示挂在顶层。 */
    async createFolder(name: string, parentId: Id = 0) {
      await createFolderRequest(name, parentId)
      await this.refreshFolders()
    },
    async renameFolder(id: Id, name: string) {
      await renameFolderRequest(id, name)
      await this.refreshFolders()
    },
    async deleteFolder(id: Id) {
      await deleteFolderRequest(id)
      await this.refreshFolders()
    },
    /** 清空文件夹：删掉该文件夹下本人的全部邮件。 */
    async clearFolder(folder: string) {
      await clearFolderRequest(folder)
      this.revision += 1
      await this.refreshFolderStats()
    },
    /** 把文件夹里本人的邮件全部标为已读。 */
    async markFolderRead(folder: string) {
      await markFolderReadRequest(folder)
      this.revision += 1
      await this.refreshFolderStats()
    },
    /** 记下要带去写信页的草稿。 */
    setDraft(draft: MailDraft) {
      this.draft = draft
    },
    /** 取走草稿：写信页读一次就清掉，下次进写信页是空白。 */
    takeDraft(): MailDraft | null {
      const draft = this.draft
      this.draft = null
      return draft
    },
    /** 退出登录时清空：下一个人不该看到上一个人的文件夹。 */
    reset() {
      this.folders = []
      this.error = ''
      this.loaded = false
      this.folderStats = []
      this.statsError = ''
      this.revision = 0
      this.draft = null
    },
  },
})
