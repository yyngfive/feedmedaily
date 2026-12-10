import React from "react";

import {AdminPanel} from "../features/admin/AdminPanel";
import {Onboarding} from "../features/onboarding/Onboarding";
import {DetailPanel} from "../features/review/DetailPanel";
import {FeedbackModal} from "../features/review/FeedbackModal";
import {FiltersSidebar} from "../features/review/FiltersSidebar";
import {PaperListSection} from "../features/review/PaperListSection";
import {useReviewWorkspace} from "../features/review/useReviewWorkspace";
import {ZoteroSaveModal} from "../features/review/ZoteroSaveModal";
import {StatusBanner} from "../shared/components/StatusBanner";
import {TopBar} from "../shared/components/TopBar";
import {useAdminActions} from "./useAdminActions";
import {useAppData} from "./useAppData";
import {useAppState} from "./useAppState";

// 应用根组件只负责加载门控、主题和功能模块组合。
export function App() {
  const state = useAppState();
  const data = useAppData(state);
  const review = useReviewWorkspace(state, data);
  const admin = useAdminActions(state, data);
  const toggleTheme = React.useCallback(() => {
    const nextResolvedTheme = state.resolvedTheme === "dark" ? "light" : "dark";
    state.setThemePreference(nextResolvedTheme === state.systemTheme ? "system" : nextResolvedTheme);
  }, [state.resolvedTheme, state.setThemePreference, state.systemTheme]);

  if (!state.profileResolved) {
    return (
      <main className="flex min-h-screen flex-col bg-[--paper] text-[--ink]">
        <TopBar message={state.message} onOpenAdmin={() => state.setAdminOpen(true)} onToggleTheme={toggleTheme} resolvedTheme={state.resolvedTheme} usingSystemTheme={state.themePreference === "system"} />
        <div className="mx-auto flex w-full max-w-5xl flex-1 items-center justify-center px-4 py-8">
          <div className="rounded-lg border border-(--line) bg-(--paper-accent) px-5 py-4 text-sm text-muted">Loading your library...</div>
        </div>
      </main>
    );
  }

  if (!state.profile) {
    return (
      <>
        {state.message ? <StatusBanner className="mx-auto mt-4 max-w-5xl" tone={state.message.tone}>{state.message.text}</StatusBanner> : null}
        <Onboarding
          busy={data.onboardingBusy}
          configFields={state.settingsConfig}
          configSaving={state.settingsConfigSaving}
          classifierModels={state.classifierModels}
          profileModels={state.profileModels}
          jobs={state.jobs}
          proposals={state.profileProposals}
          onAcceptDraft={admin.handleOnboardingAcceptDraft}
          onRejectProposal={admin.handleOnboardingRejectProposal}
          onSaveSettings={admin.handleOnboardingSaveSettings}
          onSaveAndBootstrap={admin.handleOnboardingSaveAndBootstrap}
          onTestClassifierModel={admin.handleTestClassifierModel}
        />
      </>
    );
  }

  return (
    <main className="fixed inset-0 flex flex-col overflow-hidden bg-[--paper] text-[--ink]">
      <TopBar message={state.message} onOpenAdmin={() => state.setAdminOpen(true)} onToggleTheme={toggleTheme} resolvedTheme={state.resolvedTheme} usingSystemTheme={state.themePreference === "system"} />
      {state.adminHydrationWarning ? <StatusBanner className="mx-auto mt-3 w-full max-w-375 px-4" tone="warning">{state.adminHydrationWarning}</StatusBanner> : null}
      <AdminPanel
        colorTheme={state.colorTheme}
        onColorThemeChange={state.setColorTheme}
        onJob={admin.registerJob}
        activeTab={state.adminTab}
        appMeta={state.appMeta}
        appUpdate={state.appUpdate}
        appUpdateChecking={state.appUpdateChecking}
        configFields={state.settingsConfig}
        configSaving={state.settingsConfigSaving}
        classifierModels={state.classifierModels}
        profileModels={state.profileModels}
        open={state.adminOpen}
        profile={state.profile}
        profileSaving={state.profileSaving}
        hasFeeds={state.feeds.length > 0}
        feeds={state.feeds}
        feedsSaving={state.feedsSaving}
        feedback={state.feedbackRecords}
        jobs={state.jobs}
        proposalGenerating={Boolean(data.profileProposalJob)}
        proposals={state.profileProposals}
        onClose={() => state.setAdminOpen(false)}
        appControlBusy={state.appControlBusy}
        onExitApp={() => void admin.handleExitApp()}
        onOpenAppTarget={(target) => void admin.handleOpenAppTarget(target)}
        onCheckForUpdates={() => void data.handleCheckAppUpdate()}
        onSaveConfig={admin.handleSaveConfig}
        onTestClassifierModel={admin.handleTestClassifierModel}
        onSaveProfile={admin.handleSaveProfile}
        onSaveScheduler={admin.handleSaveScheduler}
        onSaveFeeds={admin.handleSaveFeeds}
        onTabChange={state.setAdminTab}
        onDeleteScheduler={admin.handleDeleteScheduler}
        onGenerateProposal={() => void admin.handleGenerateProposal()}
        onStartVerification={(job) => void admin.handleStartVerification(job)}
        onOpenVerificationInBrowser={(job) => void admin.handleOpenVerificationInBrowser(job)}
        onSubmitVerificationXML={admin.handleSubmitVerificationXML}
        onCleanup={admin.handleCleanup}
        onCleanupReview={admin.handleCleanupReview}
        onApplyProposal={(id, selection) => void admin.handleApplyProposal(id, selection)}
        onRejectProposal={(id) => void admin.handleRejectProposal(id)}
        onRunSync={(feedURLs) => void admin.handleRunAdminJob("/api/admin/run", feedURLs)}
        onStopJob={admin.handleStopJob}
        onReclassify={admin.handleReclassify}
        onDeleteFeedback={(id) => void review.handleDeleteFeedback(id)}
        scheduler={state.scheduler}
        schedulerSaving={state.schedulerSaving}
        verificationSubmitting={state.verificationSubmitting}
        verificationSubmitError={state.verificationSubmitError}
      />
      <FeedbackModal paper={state.feedbackPaper} value={state.feedbackValue} note={state.feedbackNote} topics={state.report.topics} topicValue={state.feedbackTopic} onValueChange={state.setFeedbackValue} onTopicChange={(next) => { state.setFeedbackTopic(next); state.setFeedbackTopicTouched(true); }} onNoteChange={state.setFeedbackNote} createTopic={(label) => review.handleCreateFeedbackTopic(label)} onClose={() => state.setFeedbackPaper(null)} onSubmit={() => void review.submitFeedback()} />
      <ZoteroSaveModal paper={state.zoteroPaper} collections={review.zoteroCollections} selectedCollectionKey={review.zoteroCollectionKey} loading={review.zoteroLoading} saving={review.zoteroSaving} error={review.zoteroError} onCollectionChange={state.setZoteroCollectionKey} onClose={() => state.setZoteroPaper(null)} onSubmit={() => void review.handleSaveToZotero()} />

      <div className="mx-auto grid min-h-0 w-full max-w-375 flex-1 gap-4 overflow-hidden px-4 py-4 lg:grid-cols-[300px_minmax(0,1fr)_360px]">
        <FiltersSidebar
          dateFilter={state.dateFilter}
          feedbackFilter={state.feedbackFilter}
          journalOptions={review.journalOptions}
          selectedJournals={review.normalizedSelectedJournals}
          lastUpdateLabel={review.lastUpdateLabel}
          onDateFilterChange={state.setDateFilter}
          onFeedbackFilterChange={state.setFeedbackFilter}
          onJournalClear={() => state.setSelectedJournals([])}
          onJournalToggle={review.toggleJournalFilter}
          onReadFilterChange={state.setReadFilter}
          onReset={review.resetFilters}
          onSortChange={state.setSortOption}
          profileName={state.profile.meta.name}
          profileVersion={state.profile.meta.version}
          readFilter={state.readFilter}
          sortOption={state.sortOption}
          topicFilter={state.topicFilter}
          onTopicFilterChange={state.setTopicFilter}
          topics={state.report.topics}
        />
        <PaperListSection
          hasNoFetchedPapers={review.hasNoFetchedPapers}
          loadError={state.reportLoadError}
          loading={!state.feedsLoaded || (state.reportLoading && (state.report.home ? review.hidePartialResults : state.report.papers.length === 0))}
          markAllReadBusy={state.bulkReadSubmitting}
          scopeLoading={Boolean(state.report.home)}
          needsFeedSetup={review.needsFeedSetup}
          onMarkAllRead={() => void review.persistVisibleReadStatus()}
          onMarkSelectedRangeRead={() => void review.persistSelectedRangeReadStatus()}
          onOpenAdmin={() => state.setAdminOpen(true)}
          onResetFilters={review.resetFilters}
          onRunSync={() => void admin.handleRunAdminJob("/api/admin/run")}
          onSelectPaper={(paper) => state.setSelectedId(paper.id)}
          onStartFeedSetup={() => {
            state.setAdminTab("feeds");
            state.setAdminOpen(true);
          }}
          papers={review.visibleList}
          query={state.query}
          reportErrors={state.report.errors}
          relevance={state.relevance}
          selectedId={review.needsFeedSetup ? null : review.selectedPaperId}
          setQuery={state.setQuery}
          setRelevance={state.setRelevance}
          topics={state.report.topics}
          unreadSelectedRangeCount={review.selectedRangeUnreadPapers.length}
          unreadVisibleCount={review.visibleList.filter((paper) => !paper.read_at).length}
          visibleBaseCount={review.visibleBaseCount}
          visibleTotals={review.visibleTotals}
        />
        <DetailPanel
          paper={review.needsFeedSetup ? null : review.selectedPaper}
          isUnread={Boolean(review.selectedPaper && !review.selectedPaper.read_at)}
          markReadBusy={review.selectedPaper?.id === state.markReadRequest?.paperId && state.markReadSubmitting}
          actionsLoading={Boolean(state.report.home)}
          onMarkRead={() => review.selectedPaper && void review.persistReadStatus(review.selectedPaper.id)}
          onMarkWrong={() => review.selectedPaper && review.openFeedbackModal(review.selectedPaper)}
          onSave={() => review.selectedPaper && review.openZoteroModal(review.selectedPaper)}
        />
      </div>
    </main>
  );
}
